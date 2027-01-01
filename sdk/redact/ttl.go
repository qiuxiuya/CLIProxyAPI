package redact

import (
	"sync/atomic"
	"time"
)

// valueTTL is how long a masked value stays in memory after it was last used
// (masked again or met again). The masking records — placeholders, kinds,
// hints and counts — are kept as before; only the raw value behind a
// placeholder is let go, so data idle past this window is no longer held in
// memory. A request that still carries the value masks it again, and since
// the placeholder is a keyed hash the same placeholder comes back.
const valueTTL = 5 * time.Minute

var (
	// valueNow is the clock the TTL reads; a test replaces it.
	valueNow = time.Now
	// nextExpiry is the earliest expiry among held values, in Unix
	// nanoseconds; 0 means none is tracked. The read path checks it without
	// taking the lock and sweeps only once something is actually due.
	nextExpiry atomic.Int64
)

// purgeIfNeeded sweeps expired values when the earliest expiry has passed.
// Call it before taking mu.
func purgeIfNeeded() {
	due := nextExpiry.Load()
	if due == 0 || valueNow().UnixNano() < due {
		return
	}
	mu.Lock()
	purgeExpiredLocked(valueNow())
	mu.Unlock()
}

// purgeExpiredLocked drops the values whose TTL has passed, together with the
// shape and LRU entries that name them, rebuilds the known index from what is
// left, and arms the next sweep. Called with mu held.
func purgeExpiredLocked(now time.Time) {
	var earliest time.Time
	removedValues := false
	for p, exp := range expires {
		if now.Before(exp) {
			if earliest.IsZero() || exp.Before(earliest) {
				earliest = exp
			}
			continue
		}
		delete(values, p)
		delete(shapes, p)
		delete(used, p)
		delete(expires, p)
		removedValues = true
	}
	// scores holds the raw values as map keys too, so an expired value must
	// not linger there. It is keyed by the value itself, so drop the ones no
	// longer behind any placeholder.
	if removedValues && len(scores) > 0 {
		live := make(map[string]struct{}, len(values))
		for _, v := range values {
			live[v] = struct{}{}
		}
		for v := range scores {
			if _, ok := live[v]; !ok {
				delete(scores, v)
			}
		}
	}
	if removedValues {
		reindexKnown()
	}
	if earliest.IsZero() {
		nextExpiry.Store(0)
	} else {
		nextExpiry.Store(earliest.UnixNano())
	}
}

// markExpiry arms p's TTL and pulls the next sweep in when this is due
// earlier than what is tracked. Called with mu held.
func markExpiry(p string) {
	if expires == nil {
		expires = make(map[string]time.Time, 64)
	}
	exp := valueNow().Add(valueTTL)
	expires[p] = exp
	if cur := nextExpiry.Load(); cur == 0 || exp.UnixNano() < cur {
		nextExpiry.Store(exp.UnixNano())
	}
}
