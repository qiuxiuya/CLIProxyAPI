package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/usagestore"
)

func newUsageServiceTestServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("MANAGEMENT_PASSWORD", "test-management-key")
	t.Setenv("USAGE_DB_PATH", filepath.Join(t.TempDir(), "usage.sqlite"))
	server := newTestServer(t)
	server.usage.SetEnabled(true)
	return server
}

func usageServiceAuthRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer test-management-key")
	return req
}

func TestUsageServiceInfoReportsEmbedded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := newUsageServiceTestServer(t)

	rr := httptest.NewRecorder()
	server.engine.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/usage-service/info", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var payload struct {
		Service    string `json:"service"`
		Mode       string `json:"mode"`
		Configured bool   `json:"configured"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload.Service != "cpa-manager" || payload.Mode != "embedded" {
		t.Fatalf("info = %+v, want embedded cpa-manager", payload)
	}
}

func TestUsageServiceEndpointsRequireManagementAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := newUsageServiceTestServer(t)

	unauth := httptest.NewRecorder()
	server.engine.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/usage-service/status", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d body=%s", unauth.Code, unauth.Body.String())
	}

	auth := httptest.NewRecorder()
	server.engine.ServeHTTP(auth, usageServiceAuthRequest(http.MethodGet, "/usage-service/status"))
	if auth.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d body=%s", auth.Code, auth.Body.String())
	}
}

func TestUsageServiceSummaryAndModelPricesRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := newUsageServiceTestServer(t)
	store := server.usage.Store()
	if store == nil {
		t.Fatal("embedded usage store unavailable")
	}
	_, errInsert := store.InsertEvents(t.Context(), []usagestore.Event{
		{
			EventHash:    "hash-1",
			TimestampMS:  1700000000000,
			Timestamp:    "2023-11-14T22:13:20Z",
			Provider:     "openai",
			Model:        "gpt-4o",
			Endpoint:     "POST /v1/chat/completions",
			InputTokens:  10,
			OutputTokens: 5,
			TotalTokens:  15,
			AuthIndex:    "idx-1",
			APIKeyHash:   "abcdef",
			CreatedAtMS:  1700000000000,
		},
	})
	if errInsert != nil {
		t.Fatalf("insert events: %v", errInsert)
	}

	summaryRR := httptest.NewRecorder()
	server.engine.ServeHTTP(summaryRR, usageServiceAuthRequest(http.MethodGet, "/v0/management/usage/summary"))
	if summaryRR.Code != http.StatusOK {
		t.Fatalf("summary status = %d body=%s", summaryRR.Code, summaryRR.Body.String())
	}
	var summary struct {
		TotalRequests int64 `json:"total_requests"`
		TotalTokens   int64 `json:"total_tokens"`
	}
	if err := json.Unmarshal(summaryRR.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.TotalRequests != 1 || summary.TotalTokens != 15 {
		t.Fatalf("summary = %+v, want 1 request / 15 tokens", summary)
	}

	pricesBody := `{"prices":{"gpt-4o":{"prompt":1.5,"completion":3,"cache":0.5}}}`
	putReq := usageServiceAuthRequest(http.MethodPut, "/v0/management/model-prices")
	putReq.Body = http.NoBody
	putRR := httptest.NewRecorder()
	server.engine.ServeHTTP(putRR, putReq)
	if putRR.Code != http.StatusBadRequest {
		t.Fatalf("empty prices status = %d body=%s", putRR.Code, putRR.Body.String())
	}

	putReq = httptest.NewRequest(http.MethodPut, "/v0/management/model-prices", strings.NewReader(pricesBody))
	putReq.RemoteAddr = "127.0.0.1:12345"
	putReq.Header.Set("Authorization", "Bearer test-management-key")
	putReq.Header.Set("Content-Type", "application/json")
	putRR = httptest.NewRecorder()
	server.engine.ServeHTTP(putRR, putReq)
	if putRR.Code != http.StatusOK {
		t.Fatalf("put prices status = %d body=%s", putRR.Code, putRR.Body.String())
	}

	getRR := httptest.NewRecorder()
	server.engine.ServeHTTP(getRR, usageServiceAuthRequest(http.MethodGet, "/v0/management/model-prices"))
	if getRR.Code != http.StatusOK {
		t.Fatalf("get prices status = %d body=%s", getRR.Code, getRR.Body.String())
	}
	var prices struct {
		Prices map[string]usagestore.ModelPrice `json:"prices"`
	}
	if err := json.Unmarshal(getRR.Body.Bytes(), &prices); err != nil {
		t.Fatalf("unmarshal prices: %v", err)
	}
	if got, ok := prices.Prices["gpt-4o"]; !ok || got.Prompt != 1.5 {
		t.Fatalf("prices = %+v, want gpt-4o prompt 1.5", prices.Prices)
	}
}

func TestUsageServiceHiddenInHomeMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := newUsageServiceTestServer(t)
	server.cfg.Home.Enabled = true

	rr := httptest.NewRecorder()
	server.engine.ServeHTTP(rr, usageServiceAuthRequest(http.MethodGet, "/usage-service/status"))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("home mode status = %d body=%s", rr.Code, rr.Body.String())
	}
}
