package balance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// enableLocalProbe lets tests probe loopback relays, which production skips,
// and clears the probe cache between cases.
func enableLocalProbe(t *testing.T) {
	t.Helper()
	was := probeLocal
	probeLocal = true
	clearProbeCache()
	t.Cleanup(func() {
		probeLocal = was
		clearProbeCache()
	})
}

func TestReadPathPlainNumber(t *testing.T) {
	body := []byte(`{"data":{"balance":12.5}}`)
	parts, err := ReadPath(body, "data.balance")
	if err != nil {
		t.Fatalf("ReadPath: %v", err)
	}
	if len(parts) != 1 || parts[0].Text != "12.50" {
		t.Fatalf("parts = %+v", parts)
	}
}

func TestReadPathCurrencyAndPercent(t *testing.T) {
	body := []byte(`{"data":{"used":0.25,"cap":70,"total_available":"5.5"}}`)
	if parts, err := ReadPath(body, "$data.total_available"); err != nil || parts[0].Text != "$5.50" {
		t.Fatalf("currency parts = %+v err=%v", parts, err)
	}
	parts, err := ReadPath(body, "data.used %")
	if err != nil {
		t.Fatalf("percent: %v", err)
	}
	if parts[0].Percent == nil || *parts[0].Percent < 24.99 || *parts[0].Percent > 25.01 {
		t.Fatalf("percent part = %+v", parts[0])
	}
}

func TestReadPathArithmetic(t *testing.T) {
	body := []byte(`{"data":{"total_available":1000,"used":250}}`)
	parts, err := ReadPath(body, "$data.total_available / 500000")
	if err != nil {
		t.Fatalf("ReadPath: %v", err)
	}
	if parts[0].Text != "$0.00" {
		t.Fatalf("division part = %+v", parts[0])
	}
	parts, err = ReadPath(body, "(data.total_available - data.used) / 100")
	if err != nil {
		t.Fatalf("ReadPath: %v", err)
	}
	if parts[0].Text != "7.50" {
		t.Fatalf("arithmetic part = %+v", parts[0])
	}
}

func TestReadPathMultipleParts(t *testing.T) {
	body := []byte(`{"a":{"used":0,"cap":10},"b":{"used":3,"cap":100},"credits":{"left":70}}`)
	parts, err := ReadPath(body, "5h: a.used / a.cap %; week: b.used / b.cap %; $credits.left")
	if err != nil {
		t.Fatalf("ReadPath: %v", err)
	}
	if len(parts) != 3 {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[0].Label != "5h" || parts[1].Label != "week" || parts[2].Label != "" {
		t.Fatalf("labels = %+v", parts)
	}
	joined := JoinParts(parts)
	if !strings.Contains(joined, "5h 0%") || !strings.Contains(joined, "week 3%") || !strings.Contains(joined, "$70.00") {
		t.Fatalf("joined = %q", joined)
	}
}

func TestReadPathMissingPartReportsDash(t *testing.T) {
	body := []byte(`{"a":{"used":1}}`)
	parts, err := ReadPath(body, "here: a.used; missing: a.nope")
	if err != nil {
		t.Fatalf("ReadPath: %v", err)
	}
	if parts[1].Text != "—" || parts[1].Error == "" {
		t.Fatalf("missing part = %+v", parts[1])
	}
}

func TestReadPathArrayIndex(t *testing.T) {
	body := []byte(`{"balance_infos":[{"total_balance":"9.5"},{"total_balance":"1.0"}]}`)
	parts, err := ReadPath(body, "balance_infos[1].total_balance")
	if err != nil || parts[0].Text != "1.00" {
		t.Fatalf("array index part = %+v err=%v", parts, err)
	}
}

func TestKnownVendorSources(t *testing.T) {
	if src, ok := sourceFor(Request{BaseURL: "https://api.deepseek.com/v1"}); !ok || !src.KnownVendor {
		t.Fatalf("deepseek source = %+v ok=%v", src, ok)
	}
	if src, ok := sourceFor(Request{BaseURL: "https://api.moonshot.cn/v1"}); !ok || src.URL == "" {
		t.Fatalf("moonshot source = %+v ok=%v", src, ok)
	}
	if _, ok := sourceFor(Request{BaseURL: "https://relay.example/v1"}); ok {
		t.Fatal("unknown host should not resolve a known vendor source")
	}
}

func TestConfiguredURLOverridesKnownVendor(t *testing.T) {
	req := Request{BaseURL: "https://api.deepseek.com/v1", BalanceURL: "https://relay.example/custom", BalancePath: "data.balance"}
	src, ok := sourceFor(req)
	if !ok || src.URL != "https://relay.example/custom" || src.Field != "data.balance" {
		t.Fatalf("source = %+v ok=%v", src, ok)
	}
}

func TestNewAPIKeyPathDefault(t *testing.T) {
	req := Request{BaseURL: "https://relay.example/v1", BalanceURL: "https://relay.example/api/usage/token"}
	src, ok := sourceFor(req)
	if !ok || src.Field != newAPIKeyPath {
		t.Fatalf("source = %+v ok=%v", src, ok)
	}
}

func TestProbeFindsNewAPIKeyUsage(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/usage/token" && r.Header.Get("Authorization") == "Bearer sk-test" {
			_, _ = w.Write([]byte(`{"success":true,"data":{"total_available":1500000}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &Client{HTTP: server.Client()}
	result := ProbeBalance(context.Background(), server.URL+"/v1", "sk-test", nil, client)
	if !result.Found {
		t.Fatalf("probe did not find balance: %+v", result)
	}
	if result.URL != server.URL+"/api/usage/token" {
		t.Fatalf("probe URL = %q", result.URL)
	}
	if result.Field != newAPIKeyPath {
		t.Fatalf("probe field = %q", result.Field)
	}
}

func TestGetWithConfiguredBalance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/balance" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"balance": 42.5}})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	req := Request{
		Name:        "relay",
		BaseURL:     server.URL + "/v1",
		BalanceURL:  server.URL + "/api/balance",
		BalancePath: "data.balance",
		Key:         "sk-key",
	}
	result := Get(context.Background(), req, "")
	if !result.OK() {
		t.Fatalf("get failed: %+v", result)
	}
	if result.Text != "42.50" || result.Source != "configured" {
		t.Fatalf("result = %+v", result)
	}
}

func TestGetAutoProbeFindsRelay(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/usage/token" {
			_, _ = w.Write([]byte(`{"success":true,"data":{"total_available":2500000}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	req := Request{Name: "relay", BaseURL: server.URL + "/v1", Key: "sk-key"}
	result := Get(context.Background(), req, "")
	if !result.OK() {
		t.Fatalf("probe-backed get failed: %+v", result)
	}
	if result.Source != "probe" {
		t.Fatalf("source = %q", result.Source)
	}
	if result.Text != "$5.00" {
		t.Fatalf("text = %q, want $5", result.Text)
	}
}

func TestKeyPlaceholderExpansion(t *testing.T) {
	got := expandKeyURL("https://relay.example/balance?key={key}", "sk-a b")
	want := "https://relay.example/balance?key=sk-a+b"
	if got != want {
		t.Fatalf("expandKeyURL = %q, want %q", got, want)
	}
}

func TestReaderCachesUntilInvalidated(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"balance":3}`))
	}))
	defer server.Close()

	reader := NewReader()
	reqs := []Request{{Name: "p", BaseURL: server.URL + "/v1", BalanceURL: server.URL + "/balance", BalancePath: "balance"}}
	reader.Snapshot(context.Background(), reqs, false)
	reader.Snapshot(context.Background(), reqs, false)
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (cached)", calls)
	}
	reader.Invalidate()
	reader.Snapshot(context.Background(), reqs, false)
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 after invalidate", calls)
	}
}
