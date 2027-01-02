package balance

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

// httpMethodGet is the default balance request method.
const httpMethodGet = "GET"

// probeCache keeps what an automatic relay probe learned: a hit URL for
// probeHit, an empty URL (no endpoint answered) for probeMiss, or an
// unreachable relay for probeDown. Anything expired is forgotten.
var probeCache = struct {
	sync.Mutex
	entries map[string]probeEntry
}{entries: make(map[string]probeEntry)}

// probeCacheKey is what a probe is remembered by: the origins and a hash of
// the key, never the key itself.
func probeCacheKey(origins []string, key string) string {
	sum := sha256.Sum256([]byte(key))
	return strings.Join(origins, " ") + " " + hex.EncodeToString(sum[:8])
}

func lookupProbeCache(cacheKey string) (probeEntry, bool) {
	probeCache.Lock()
	defer probeCache.Unlock()
	entry, ok := probeCache.entries[cacheKey]
	if !ok {
		return probeEntry{}, false
	}
	if !entry.until.After(time.Now()) {
		delete(probeCache.entries, cacheKey)
		return probeEntry{}, false
	}
	return entry, true
}

func storeProbeCache(cacheKey, url string, ttl time.Duration) {
	probeCache.Lock()
	defer probeCache.Unlock()
	probeCache.entries[cacheKey] = probeEntry{url: url, until: time.Now().Add(ttl)}
}

// storeProbeCacheGeneric remembers an endpoint whose reply is read by its
// shape rather than by a field path (generic.go).
func storeProbeCacheGeneric(cacheKey, url string) {
	probeCache.Lock()
	defer probeCache.Unlock()
	probeCache.entries[cacheKey] = probeEntry{url: url, until: time.Now().Add(probeHit), generic: true}
}

// clearProbeCache forgets every remembered probe, for tests and for a
// configuration change that may have moved a relay.
func clearProbeCache() {
	probeCache.Lock()
	defer probeCache.Unlock()
	probeCache.entries = make(map[string]probeEntry)
}
