package balance

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// balanceReadStagger spreads concurrent balance reads to one origin so a
// provider with many keys does not burst its balance endpoint.
const balanceReadStagger = 50 * time.Millisecond

// balanceRetryBase and balanceRetryMax bound the exponential backoff applied
// after a 429 from a balance endpoint.
const (
	balanceRetryBase = 5 * time.Second
	balanceRetryMax  = 15 * time.Minute
)

// rateLimiter tracks a per-origin cooldown after a 429, remembering the
// Retry-After the vendor asked for, and staggers concurrent reads.
type rateLimiter struct {
	mu        sync.Mutex
	until     map[string]time.Time
	lastStart map[string]time.Time
	nowFunc   func() time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{
		until:     make(map[string]time.Time),
		lastStart: make(map[string]time.Time),
		nowFunc:   time.Now,
	}
}

// balanceReadLimits is the process-wide balance read limiter.
var balanceReadLimits = newRateLimiter()

func (l *rateLimiter) now() time.Time {
	if l != nil && l.nowFunc != nil {
		return l.nowFunc()
	}
	return time.Now()
}

// wait blocks until the origin may be read again, or ctx ends first. It also
// spaces concurrent reads to the same origin by balanceReadStagger.
func (l *rateLimiter) wait(ctx context.Context, url string) error {
	if l == nil {
		return nil
	}
	now := l.now()
	l.mu.Lock()
	if until, ok := l.until[url]; ok && now.Before(until) {
		wait := until.Sub(now)
		l.mu.Unlock()
		return &rateLimitError{wait: wait}
	}
	last, ok := l.lastStart[url]
	if ok && now.Sub(last) < balanceReadStagger {
		delay := balanceReadStagger - now.Sub(last)
		l.lastStart[url] = now.Add(delay)
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		return nil
	}
	l.lastStart[url] = now
	l.mu.Unlock()
	return nil
}

// observe records a response: a 429 sets (or extends) the origin's cooldown
// using Retry-After when given; a success clears it.
func (l *rateLimiter) observe(url string, resp *http.Response) {
	if l == nil || resp == nil {
		return
	}
	if resp.StatusCode != http.StatusTooManyRequests {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			l.clear(url)
		}
		return
	}
	wait := parseRetryAfter(resp.Header.Get("Retry-After"))
	if wait <= 0 {
		wait = balanceRetryBase
	}
	if wait > balanceRetryMax {
		wait = balanceRetryMax
	}
	l.mu.Lock()
	l.until[url] = l.now().Add(wait)
	l.mu.Unlock()
}

func (l *rateLimiter) clear(url string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.until, url)
	l.mu.Unlock()
}

// rateLimitError says how long a balance endpoint asked to be left alone.
type rateLimitError struct{ wait time.Duration }

func (e *rateLimitError) Error() string {
	wait := e.wait.Round(time.Second)
	if wait < time.Second {
		wait = time.Second
	}
	return "429 Too Many Requests; balance lookup paused, retry after " + wait.String()
}

// parseRetryAfter reads a Retry-After header: seconds, or an HTTP date.
func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(raw); err == nil {
		return time.Until(when)
	}
	return 0
}
