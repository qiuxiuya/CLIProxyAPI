package balance

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// new-api and one-api protocol paths, shared by the automatic relay probe
// and by the defaults applied when a provider names one of these URLs
// without a Balance Path.
const (
	newAPIKeyUsage  = "/api/usage/token"
	newAPIUserSelf  = "/api/user/self"
	newAPIQuotaPath = "$data.quota / 500000"
	newAPIKeyPath   = "$data.total_available / 500000"
	sub2APIProfile  = "/api/v1/user/profile"
	// sub2APIKeyUsage is a sub2api panel's usage query for a key, answering
	// what is left on it (remaining/balance, USD) without a login. It lives
	// under the gateway's /v1 group (backend/internal/server/routes/gateway.go).
	sub2APIKeyUsage = "/v1/usage"
)

// balanceProbes are the relay endpoints asked when a provider has no Balance
// URL of its own: sub2api's key usage query first, then new-api's.
var balanceProbes = []string{sub2APIKeyUsage, newAPIKeyUsage}

const (
	probeHit  = 24 * time.Hour
	probeMiss = 6 * time.Hour
	probeDown = 5 * time.Minute
)

type probeEntry struct {
	url   string
	until time.Time
}

// ProbeResult reports the outcome of an automatic relay balance probe.
type ProbeResult struct {
	Found  bool
	URL    string
	Field  string
	Error  string
	Status int
}

// ProbeBalance asks the well-known relay balance endpoints for a readable
// amount, returning the endpoint and field that worked, or an error. It is
// used for custom providers with no explicit Balance URL, and is bounded by
// the caller's context.
func ProbeBalance(ctx context.Context, baseURL, key string, headers map[string]string, client *Client) ProbeResult {
	origins := probeOrigins(baseURL)
	if len(origins) == 0 {
		return ProbeResult{Error: "base url has no origin to probe"}
	}
	if client == nil {
		client = DefaultClient()
	}

	var lastErr string
	var lastStatus int
	for _, origin := range origins {
		for _, path := range balanceProbes {
			candidate := origin + path
			body, status, err := client.get(ctx, candidate, key, headers, nil)
			if err != nil {
				lastErr = err.Error()
				lastStatus = status
				continue
			}
			field := defaultFieldForURL(candidate)
			if field == "" {
				field = newAPIKeyPath
			}
			if _, errRead := ReadPath(body, field); errRead != nil {
				lastErr = errRead.Error()
				lastStatus = status
				continue
			}
			return ProbeResult{Found: true, URL: candidate, Field: field, Status: status}
		}
	}
	if lastErr == "" {
		lastErr = "no relay balance endpoint responded"
	}
	return ProbeResult{Error: lastErr, Status: lastStatus}
}

// probeOrigins derives the origin URLs (scheme + host) a provider's base URL
// may serve a relay balance query on. The base URL's own origin is first;
// a trailing "/v1" is stripped so both forms are tried.
func probeOrigins(raw string) []string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(u string) {
		u = strings.TrimRight(u, "/")
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	base := parsed.Scheme + "://" + parsed.Host
	add(base)
	trimmed := strings.TrimRight(parsed.Path, "/")
	if candidates := strings.TrimSuffix(trimmed, "/v1"); candidates != trimmed {
		add(base + candidates)
	}
	return out
}

// ResolveSource decides how a request's balance is read: an explicit Balance
// URL, a known vendor host, or (when probe is true) an automatic relay probe.
func ResolveSource(ctx context.Context, req Request, client *Client, probe bool) (Source, bool, error) {
	if src, ok := sourceFor(req); ok {
		return src, false, nil
	}
	if !probe {
		return Source{}, false, nil
	}
	result := ProbeBalance(ctx, req.BaseURL, req.Key, req.Headers, client)
	if !result.Found {
		if result.Error != "" {
			return Source{}, false, fmt.Errorf("balance probe: %s", result.Error)
		}
		return Source{}, false, errors.New("balance probe found no endpoint")
	}
	// Re-resolve through sourceFor with the found URL so a well-known reply
	// shape (sub2api's unit-bearing usage reply) gets its dedicated reader
	// instead of the bare default field.
	probed := req
	probed.BalanceURL = result.URL
	if src, ok := sourceFor(probed); ok {
		return src, true, nil
	}
	return Source{
		URL:    result.URL,
		Field:  result.Field,
		Method: "GET",
	}, true, nil
}
