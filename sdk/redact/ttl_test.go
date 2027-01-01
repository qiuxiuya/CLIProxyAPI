package redact

import (
	"strings"
	"testing"
	"time"
)

// clockNow is a controllable clock for the TTL tests.
type clockNow struct{ t time.Time }

func (c *clockNow) now() time.Time { return c.t }

// withValueClock replaces the TTL clock for one test and restores it after.
func withValueClock(t *testing.T, start time.Time) *clockNow {
	t.Helper()
	clock := &clockNow{t: start}
	was := valueNow
	valueNow = clock.now
	nextExpiry.Store(0)
	t.Cleanup(func() {
		valueNow = was
		nextExpiry.Store(0)
		Forget()
	})
	return clock
}

func TestValueTTLExpiresAfterFiveMinutes(t *testing.T) {
	Forget()
	clock := withValueClock(t, time.Unix(1_700_000_000, 0))

	secret := "sk-proj-TTLTEST-abcdef123456"
	masked, n := Mask("key "+secret, Options{Secrets: true})
	if n == 0 || !strings.Contains(masked, "{{") {
		t.Fatalf("value not masked: %q n=%d", masked, n)
	}
	if got, ok := Value(placeholderOf(t, masked)); !ok || got != secret {
		t.Fatalf("value right after masking = %q ok=%v", got, ok)
	}

	// Just before the TTL elapses the value is still held.
	clock.t = clock.t.Add(valueTTL - time.Second)
	if got, ok := Value(placeholderOf(t, masked)); !ok || got != secret {
		t.Fatalf("value should still be held before TTL: %q ok=%v", got, ok)
	}

	// Just past the TTL, the next read sweeps it away.
	clock.t = clock.t.Add(2 * time.Second)
	if got, ok := Value(placeholderOf(t, masked)); ok {
		t.Fatalf("value should be gone after TTL, got %q", got)
	}
}

func TestValueTTLIsPushedOutByUse(t *testing.T) {
	Forget()
	clock := withValueClock(t, time.Unix(1_700_000_000, 0))

	secret := "sk-proj-TTLREF-abcdef123456"
	masked, _ := Mask("key "+secret, Options{Secrets: true})
	p := placeholderOf(t, masked)

	// Masking the same value again refreshes its TTL.
	clock.t = clock.t.Add(4 * time.Minute)
	Mask("again "+secret, Options{Secrets: true})

	// 4 more minutes later (8 from the first masking): still held.
	clock.t = clock.t.Add(4 * time.Minute)
	if _, ok := Value(p); !ok {
		t.Fatal("value expired despite being used again within the window")
	}

	// Past the refreshed TTL it goes.
	clock.t = clock.t.Add(2 * time.Minute)
	purgeIfNeeded()
	if _, ok := Value(p); ok {
		t.Fatal("value should expire after its refreshed TTL")
	}
}

func TestRestoreAfterTTLFallsBackToPlaceholder(t *testing.T) {
	Forget()
	clock := withValueClock(t, time.Unix(1_700_000_000, 0))

	secret := "sk-proj-TTLRESTORE-abcdef123456"
	masked, _ := Mask("key "+secret, Options{Secrets: true})
	p := placeholderOf(t, masked)

	clock.t = clock.t.Add(valueTTL + time.Minute)
	purgeIfNeeded()

	// Restore no longer puts the value back; the placeholder stays as it is.
	if got := Restore(masked, false); got != masked {
		t.Fatalf("restore after TTL = %q, want the placeholder unchanged", got)
	}
	// Masking the same value again yields the same placeholder (keyed hash).
	again, _ := Mask("key "+secret, Options{Secrets: true})
	if placeholderOf(t, again) != p {
		t.Fatalf("re-masking should reproduce placeholder %s, got %s", p, placeholderOf(t, again))
	}
}

// placeholderOf returns the first placeholder in s.
func placeholderOf(t *testing.T, s string) string {
	t.Helper()
	loc := placeholderRe.FindString(s)
	if loc == "" {
		t.Fatalf("no placeholder in %q", s)
	}
	return loc
}

// workOf returns the kind portion of a placeholder, for the record's Kind.
func workOf(s string) string {
	p := placeholderRe.FindString(s)
	if p == "" {
		return ""
	}
	return kindOf(p)
}

// A value's model score is keyed by the raw value, so it must not outlive the
// value's TTL.
func TestScoresDroppedWithExpiredValue(t *testing.T) {
	Forget()
	clock := withValueClock(t, time.Unix(1_700_000_000, 0))

	secret := "sk-proj-TTLSCORE-abcdef123456"
	masked, _ := Mask("key "+secret, Options{Secrets: true})
	if masked == "" {
		t.Fatal("not masked")
	}
	mu.Lock()
	scores[secret] = 9
	mu.Unlock()

	clock.t = clock.t.Add(valueTTL + time.Second)
	purgeIfNeeded()

	mu.RLock()
	_, still := scores[secret]
	mu.RUnlock()
	if still {
		t.Fatal("a value's score should be dropped with the value's TTL")
	}
}
