package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func balanceTestConfig(t *testing.T, baseURL string) *config.Config {
	t.Helper()
	return &config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name:        "relay",
				BaseURL:     baseURL,
				BalanceURL:  baseURL + "/balance",
				BalancePath: "data.balance",
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "sk-test"},
				},
			},
		},
	}
}

func balanceTestRouter(h *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/provider-balances", h.GetProviderBalances)
	r.POST("/provider-balances/fetch", h.FetchProviderBalance)
	return r
}

func TestGetProviderBalancesReadsConfiguredProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/balance" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"balance": 9.75}})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	h := NewHandler(balanceTestConfig(t, server.URL), "", nil)
	router := balanceTestRouter(h)

	req := httptest.NewRequest(http.MethodGet, "/provider-balances?refresh=true", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Providers []struct {
			Name   string `json:"name"`
			Text   string `json:"text"`
			Error  string `json:"error"`
			Source string `json:"source"`
		} `json:"providers"`
	}
	if errDecode := json.Unmarshal(rec.Body.Bytes(), &payload); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	if len(payload.Providers) != 1 {
		t.Fatalf("providers = %+v", payload.Providers)
	}
	got := payload.Providers[0]
	if got.Text != "9.75" || got.Source != "configured" || got.Error != "" {
		t.Fatalf("provider balance = %+v", got)
	}
}

func TestFetchProviderBalanceSelectsByName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/balance" {
			_, _ = w.Write([]byte(`{"data":{"balance":42}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	h := NewHandler(balanceTestConfig(t, server.URL), "", nil)
	router := balanceTestRouter(h)

	req := httptest.NewRequest(http.MethodPost, "/provider-balances/fetch?name=relay", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var result struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if errDecode := json.Unmarshal(rec.Body.Bytes(), &result); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	if result.Text != "42" || result.Name != "relay" {
		t.Fatalf("result = %+v", result)
	}
}

func TestFetchProviderBalanceUnknownProvider404(t *testing.T) {
	h := NewHandler(&config.Config{}, "", nil)
	router := balanceTestRouter(h)

	req := httptest.NewRequest(http.MethodPost, "/provider-balances/fetch?name=missing", strings.NewReader(""))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBalanceRequestsSkipDisabledAndKeylessProviders(t *testing.T) {
	h := NewHandler(&config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{
			{Name: "disabled", Disabled: true, BaseURL: "https://a.example", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "k"}}},
			{Name: "no-key", BaseURL: "https://b.example"},
			{Name: "ok", BaseURL: "https://c.example", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "k"}}},
		},
	}, "", nil)
	reqs := h.balanceRequests(h.configSnapshot())
	if len(reqs) != 1 || reqs[0].Name != "ok" {
		t.Fatalf("requests = %+v", reqs)
	}
	// A provider with an explicit balance URL but no key still counts.
	h2 := NewHandler(&config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{
			{Name: "token-only", BaseURL: "https://d.example", BalanceURL: "https://d.example/balance", BalanceToken: "acct"},
		},
	}, "", nil)
	reqs = h2.balanceRequests(h2.configSnapshot())
	if len(reqs) != 1 || reqs[0].Name != "token-only" {
		t.Fatalf("token-only requests = %+v", reqs)
	}
}

func TestProviderBalanceContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	h := NewHandler(balanceTestConfig(t, server.URL), "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/provider-balances?refresh=true", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	router := balanceTestRouter(h)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
}
