package balance

import (
	"context"
	"strings"
	"sync"
	"time"
)

// ProviderBalance is the resolved balance for one configured custom provider.
type ProviderBalance struct {
	// Name is the provider's configured name.
	Name string `json:"name"`
	// BaseURL is the provider's configured base URL.
	BaseURL string `json:"base_url,omitempty"`
	// Text is the joined balance amounts, e.g. "$12.34" or "5h 0% · $70.00".
	Text string `json:"text,omitempty"`
	// Parts are the individual labeled amounts when the source produced them.
	Parts []Part `json:"parts,omitempty"`
	// Source records where the amount came from: "configured", "known" or "probe".
	Source string `json:"source,omitempty"`
	// BalanceURL is the resolved endpoint that was queried.
	BalanceURL string `json:"balance_url,omitempty"`
	// Error explains a failed read, empty when available.
	Error string `json:"error,omitempty"`
	// Status is the upstream HTTP status, 0 when unreachable.
	Status int `json:"status,omitempty"`
	// ObservedAt is when this balance was read.
	ObservedAt time.Time `json:"observed_at,omitempty"`
}

// OK reports whether the balance was read successfully.
func (b ProviderBalance) OK() bool { return b.Error == "" && b.Text != "" }

// Get reads one provider's balance. It resolves the source (configured,
// known vendor or probe) and performs the request within ctx.
func Get(ctx context.Context, req Request, proxyURL string) ProviderBalance {
	out := ProviderBalance{Name: req.Name, BaseURL: req.BaseURL}
	client := NewClient(proxyURL)
	src, probed, errSource := ResolveSource(ctx, req, client, true)
	if errSource != nil {
		out.Error = errSource.Error()
		return out
	}
	if src.URL == "" {
		out.Error = "no balance source configured for this provider"
		return out
	}
	out.BalanceURL = src.URL
	switch {
	case probed:
		out.Source = "probe"
	case req.BalanceURL != "":
		out.Source = "configured"
	default:
		out.Source = "known"
	}
	result := client.Read(ctx, req, src)
	out.Text = result.Text
	out.Parts = result.Parts
	out.Error = result.Error
	out.Status = result.Status
	out.ObservedAt = time.Now().UTC()
	return out
}

// Snapshot is the cached result of reading every custom provider's balance.
type Snapshot struct {
	Providers []ProviderBalance `json:"providers"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// Reader coordinates balance reads with a short-lived cache keyed by the
// provider set, so the sidebar can poll cheaply and refreshes after edits.
type Reader struct {
	mu       sync.Mutex
	cache    Snapshot
	hasCache bool
	cacheKey string
	cacheTTL time.Duration
	nowFunc  func() time.Time
}

// NewReader returns a Reader with a default cache TTL.
func NewReader() *Reader {
	return &Reader{cacheTTL: 60 * time.Second, nowFunc: time.Now}
}

// SetCacheTTL overrides the cache lifetime.
func (r *Reader) SetCacheTTL(ttl time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cacheTTL = ttl
	r.mu.Unlock()
}

// Snapshot returns the current cached snapshot, reading the providers when
// the cache is cold, expired or the provider signature changed.
func (r *Reader) Snapshot(ctx context.Context, providers []Request, force bool) Snapshot {
	if r == nil {
		return Snapshot{Providers: readAll(ctx, providers)}
	}
	key := providerSignature(providers)
	now := r.nowFunc()

	r.mu.Lock()
	if !force && r.hasCache && r.cacheKey == key && now.Sub(r.cache.UpdatedAt) < r.cacheTTL {
		cached := r.cache
		r.mu.Unlock()
		return cached
	}
	r.mu.Unlock()

	snapshot := Snapshot{Providers: readAll(ctx, providers), UpdatedAt: now.UTC()}

	r.mu.Lock()
	r.cache = snapshot
	r.cacheKey = key
	r.hasCache = true
	r.mu.Unlock()
	return snapshot
}

// Invalidate clears the cache so the next Snapshot rereads.
func (r *Reader) Invalidate() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.hasCache = false
	r.mu.Unlock()
}

func providerSignature(providers []Request) string {
	var b strings.Builder
	for _, p := range providers {
		b.WriteString(p.Name)
		b.WriteByte('|')
		b.WriteString(p.BaseURL)
		b.WriteByte('|')
		b.WriteString(p.BalanceURL)
		b.WriteByte('|')
		b.WriteString(p.BalancePath)
		b.WriteByte('|')
		b.WriteString(p.BalanceMethod)
		b.WriteByte('|')
		b.WriteString(p.Key)
		b.WriteByte('\n')
	}
	return b.String()
}

func readAll(ctx context.Context, providers []Request) []ProviderBalance {
	out := make([]ProviderBalance, 0, len(providers))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, req := range providers {
		wg.Add(1)
		go func(req Request) {
			defer wg.Done()
			b := Get(ctx, req, req.ProxyURL)
			mu.Lock()
			out = append(out, b)
			mu.Unlock()
		}(req)
	}
	wg.Wait()
	return out
}
