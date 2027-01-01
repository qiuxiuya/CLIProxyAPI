package balance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A sub2api relay answers its key usage query at /v1/usage, returning
// remaining/balance in USD. The probe must find it for a provider with no
// explicit Balance URL.
func TestProbeFindsSub2APIKeyUsage(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == sub2APIKeyUsage && r.Header.Get("Authorization") == "Bearer sk-test" {
			_, _ = w.Write([]byte(`{"mode":"unrestricted","isValid":true,"planName":"wallet","remaining":299.72,"balance":299.72,"unit":"USD"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &Client{HTTP: server.Client()}
	result := ProbeBalance(context.Background(), server.URL+"/v1", "sk-test", nil, client)
	if !result.Found {
		t.Fatalf("probe did not find sub2api usage: %+v", result)
	}
	if result.URL != server.URL+sub2APIKeyUsage {
		t.Fatalf("probe URL = %q", result.URL)
	}
	if result.Field != "$remaining" {
		t.Fatalf("probe field = %q, want $remaining", result.Field)
	}
}

func TestGetWithSub2APIProbeReturnsBalance(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == sub2APIKeyUsage {
			_, _ = w.Write([]byte(`{"remaining":12.5,"balance":12.5,"unit":"USD"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	req := Request{Name: "apifuli", BaseURL: server.URL + "/v1", Key: "sk-test"}
	result := Get(context.Background(), req, "")
	if !result.OK() {
		t.Fatalf("get failed: %+v", result)
	}
	if result.Text != "$12.50" || result.Source != "probe" {
		t.Fatalf("result = %+v", result)
	}
}

// sub2api's probe is tried before new-api's, so a relay serving only
// /api/usage/token still resolves.
func TestProbeFallsBackToNewAPI(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == newAPIKeyUsage {
			_, _ = w.Write([]byte(`{"success":true,"data":{"total_available":1500000}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := &Client{HTTP: server.Client()}
	result := ProbeBalance(context.Background(), server.URL+"/v1", "sk-test", nil, client)
	if !result.Found || result.URL != server.URL+newAPIKeyUsage {
		t.Fatalf("probe = %+v", result)
	}
}
