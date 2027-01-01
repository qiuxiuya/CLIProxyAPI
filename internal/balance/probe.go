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
//
// A hit is remembered for 24h, a miss for 6h, and an unreachable relay for
// 5min, so a provider whose balance can't be probed isn't retried on every
// poll.
func ProbeBalance(ctx context.Context, baseURL, key string, headers map[string]string, client *Client) ProbeResult {
	origins := probeOrigins(baseURL)
	if len(origins) == 0 {
		return ProbeResult{Error: "base url has no origin to probe"}
	}
	if client == nil {
		client = DefaultClient()
	}

	cacheKey := probeCacheKey(origins, key)
	if cached, ok := lookupProbeCache(cacheKey); ok {
		if cached.url == "" {
			return ProbeResult{Error: "no relay balance endpoint answered a balance"}
		}
		field := defaultFieldForURL(cached.url)
		if field == "" {
			field = newAPIKeyPath
		}
		return ProbeResult{Found: true, URL: cached.url, Field: field}
	}

	var lastErr string
	var lastStatus int
	reached := false
	for _, origin := range origins {
		for _, path := range balanceProbes {
			candidate := origin + path
			body, status, err := client.ask(ctx, candidate, key, headers, httpMethodGet, "")
			if status != 0 {
				reached = true
			}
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
			storeProbeCache(cacheKey, candidate, probeHit)
			return ProbeResult{Found: true, URL: candidate, Field: field, Status: status}
		}
	}
	if ctx.Err() != nil {
		return ProbeResult{Error: "probe cancelled", Status: lastStatus}
	}
	wait := probeMiss
	if !reached {
		wait = probeDown
	}
	storeProbeCache(cacheKey, "", wait)
	if lastErr == "" {
		lastErr = "no relay balance endpoint responded"
	}
	return ProbeResult{Error: lastErr, Status: lastStatus}
}

// noProbeHosts are relays whose keys are told their balance some other way or
// not at all, so a blind probe would only waste a request.
var noProbeHosts = []string{"opencode.ai", "api.cline.bot", "api.synthetic.new"}

// probeLocal lets tests point a probe at a loopback relay, which production
// never asks.
var probeLocal bool

// notProbed reports a host never asked a relay's balance query: this computer,
// a known vendor's host, or one listed in noProbeHosts.
func notProbed(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return true
	}
	if !probeLocal && (host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "::1" || strings.HasPrefix(host, "127.")) {
		return true
	}
	for _, blocked := range noProbeHosts {
		if host == blocked || strings.HasSuffix(host, "."+blocked) {
			return true
		}
	}
	if _, ok := knownVendorSource(Request{BaseURL: "https://" + host}); ok {
		return true
	}
	return false
}

// probeOrigins derives the origin URLs (scheme + host) a provider's base URL
// may serve a relay balance query on. The base URL's own origin is first;
// a trailing "/v1" is stripped so both forms are tried.
func probeOrigins(raw string) []string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil
	}
	if notProbed(parsed.Hostname()) {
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
	// An account query left without its token asks the same panel's key
	// query instead, so resolution sees the effective URL.
	req = keyQueryOf(req)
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
