package balance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBalanceMethodOf(t *testing.T) {
	if got, err := balanceMethodOf(""); err != nil || got != http.MethodGet {
		t.Fatalf("empty method = %q err=%v, want GET", got, err)
	}
	if got, err := balanceMethodOf(" post "); err != nil || got != http.MethodPost {
		t.Fatalf("post method = %q err=%v", got, err)
	}
	if _, err := balanceMethodOf("DELETE"); err == nil {
		t.Fatal("DELETE must be refused")
	}
}

func TestBalanceAuthorization(t *testing.T) {
	if got := balanceAuthorization("eyJhbGci.eyJzdWI.sig"); got != "Bearer eyJhbGci.eyJzdWI.sig" {
		t.Fatalf("JWT authorization = %q", got)
	}
	if got := balanceAuthorization("access-token"); got != "access-token" {
		t.Fatalf("bare token authorization = %q", got)
	}
	if got := balanceAuthorization("Bearer x"); got != "Bearer x" {
		t.Fatalf("prefixed authorization = %q", got)
	}
}

func TestPostBalanceMethodSendsPost(t *testing.T) {
	var method string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		_, _ = w.Write([]byte(`{"balance":3}`))
	}))
	defer server.Close()

	req := Request{
		Name:          "relay",
		BaseURL:       server.URL + "/v1",
		BalanceURL:    server.URL + "/balance",
		BalancePath:   "balance",
		BalanceMethod: "POST",
	}
	if res := Get(context.Background(), req, ""); !res.OK() {
		t.Fatalf("get failed: %+v", res)
	}
	if method != http.MethodPost {
		t.Fatalf("request method = %q, want POST", method)
	}
}

func TestRefusalEnvelopeIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// new-api answers a refusal with HTTP 200 and success:false.
		_, _ = w.Write([]byte(`{"success":false,"message":"令牌已过期"}`))
	}))
	defer server.Close()

	req := Request{
		Name:       "relay",
		BaseURL:    server.URL + "/v1",
		BalanceURL: server.URL + "/api/usage/token",
		Key:        "sk",
	}
	res := Get(context.Background(), req, "")
	if res.Error == "" || !strings.Contains(res.Error, "令牌已过期") {
		t.Fatalf("refusal not surfaced: %+v", res)
	}
}

func TestNewAPIUserHintAdded(t *testing.T) {
	hinted := newAPIUserHint("无权进行此操作，未提供 New-Api-User")
	if !strings.Contains(hinted, "user ID") {
		t.Fatalf("hint missing: %q", hinted)
	}
	if got := newAPIUserHint("some other refusal"); got != "some other refusal" {
		t.Fatalf("unrelated message changed: %q", got)
	}
}

func TestKeyQueryOfRewritesAccountQueryWithoutToken(t *testing.T) {
	req := Request{BalanceURL: "https://relay.example/api/user/self", BalancePath: "$data.quota / 500000", Key: "sk-1"}
	got := keyQueryOf(req)
	if got.BalanceURL != "https://relay.example/api/usage/token" {
		t.Fatalf("rewritten URL = %q", got.BalanceURL)
	}
	if got.BalancePath != "" {
		t.Fatalf("default field should be cleared, got %q", got.BalancePath)
	}

	// A token keeps the account query as the user set it.
	withToken := req
	withToken.BalanceToken = "acct-token"
	if kept := keyQueryOf(withToken); kept.BalanceURL != req.BalanceURL {
		t.Fatalf("account query with token was rewritten to %q", kept.BalanceURL)
	}

	// A user authorization header takes precedence.
	withHeader := req
	withHeader.Headers = map[string]string{"Authorization": "Bearer mine"}
	if kept := keyQueryOf(withHeader); kept.BalanceURL != req.BalanceURL {
		t.Fatalf("account query with own Authorization header was rewritten to %q", kept.BalanceURL)
	}
}

func TestKeyNotTokenDropsKeyPastedAsToken(t *testing.T) {
	req := keyNotToken(Request{Key: "sk-1", BalanceToken: "Bearer sk-1"})
	if req.BalanceToken != "" {
		t.Fatalf("token = %q, want empty", req.BalanceToken)
	}
	other := keyNotToken(Request{Key: "sk-1", BalanceToken: "acct"})
	if other.BalanceToken != "acct" {
		t.Fatalf("distinct token dropped: %q", other.BalanceToken)
	}
}

func TestUserIDHeaderFromNumericHeaderName(t *testing.T) {
	headers := userIDHeader(map[string]string{"12345": "", "X-Other": "v"})
	if headers[newAPIUserHeader] != "12345" {
		t.Fatalf("headers = %+v", headers)
	}
	if _, ok := headers["12345"]; ok {
		t.Fatalf("numeric header name was kept: %+v", headers)
	}
}

func TestUnlimitedNewAPIKeyReadsAccountQuota(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"unlimited_quota":true,"user_quota":{"total_available":2500000}}}`))
	}))
	defer server.Close()

	req := Request{
		Name:       "relay",
		BaseURL:    server.URL + "/v1",
		BalanceURL: server.URL + "/api/usage/token",
		Key:        "sk",
	}
	res := Get(context.Background(), req, "")
	if !res.OK() {
		t.Fatalf("read failed: %+v", res)
	}
	if res.Text != "$5.00" {
		t.Fatalf("account quota text = %q, want $5.00", res.Text)
	}
}

func TestUnlimitedNewAPIKeyWithoutUserQuotaErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"unlimited_quota":true}}`))
	}))
	defer server.Close()

	req := Request{Name: "relay", BaseURL: server.URL + "/v1", BalanceURL: server.URL + "/api/usage/token", Key: "sk"}
	res := Get(context.Background(), req, "")
	if res.Error == "" {
		t.Fatalf("expected an error for an unlimited key with no user_quota, got %+v", res)
	}
}

func TestProbeCacheHitAndMiss(t *testing.T) {
	enableLocalProbe(t)
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"remaining":7}`))
	}))
	defer server.Close()

	client := &Client{HTTP: server.Client()}
	first := ProbeBalance(context.Background(), server.URL+"/v1", "sk-cache", nil, client)
	if !first.Found {
		t.Fatalf("first probe failed: %+v", first)
	}
	before := calls
	second := ProbeBalance(context.Background(), server.URL+"/v1", "sk-cache", nil, client)
	if !second.Found || second.URL != first.URL {
		t.Fatalf("cached probe = %+v, want %+v", second, first)
	}
	if calls != before {
		t.Fatalf("cached probe made %d extra requests", calls-before)
	}
}

func TestProbeSkipsKnownVendorAndLoopbackByDefault(t *testing.T) {
	was := probeLocal
	probeLocal = false
	t.Cleanup(func() { probeLocal = was })

	if notProbed("api.deepseek.com") != true {
		t.Fatal("known vendor host must not be probed")
	}
	if notProbed("127.0.0.1") != true {
		t.Fatal("loopback must not be probed by default")
	}
	if notProbed("relay.example") != false {
		t.Fatal("a relay host should be probed")
	}
}

func TestRateLimiterBackoffAndClear(t *testing.T) {
	limiter := newRateLimiter()
	now := time.Now()
	limiter.nowFunc = func() time.Time { return now }

	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": []string{"30"}}}
	limiter.observe("https://relay.example/v1/usage", resp)

	if err := limiter.wait(context.Background(), "https://relay.example/v1/usage"); err == nil {
		t.Fatal("expected a rate-limit error after a 429")
	}

	now = now.Add(31 * time.Second)
	if err := limiter.wait(context.Background(), "https://relay.example/v1/usage"); err != nil {
		t.Fatalf("cooldown should have expired: %v", err)
	}

	limiter.observe("https://relay.example/v1/usage", &http.Response{StatusCode: http.StatusOK})
	if _, ok := limiter.until["https://relay.example/v1/usage"]; ok {
		t.Fatal("a successful read should clear the cooldown")
	}
}
