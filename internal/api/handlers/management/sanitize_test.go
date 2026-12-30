package management

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestSanitizeConfigHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := t.TempDir() + "/config.yaml"
	if errWrite := os.WriteFile(path, []byte("{}\n"), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	h := NewHandler(&config.Config{}, path, nil)
	r := gin.New()
	r.GET("/sanitize", h.GetSanitize)
	r.PUT("/sanitize", h.PutSanitize)
	r.PATCH("/sanitize", h.PutSanitize)

	body := `{"enabled":true,"secrets":true,"personal":true,"words":["Acme","acme"],"words-any-case":true,"max-bytes":4096}`
	req := httptest.NewRequest(http.MethodPut, "/sanitize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sanitize", nil))
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET body=%s err=%v", w.Body.String(), err)
	}
	if got["enabled"] != true || got["max-bytes"] != float64(4096) {
		t.Fatalf("GET body=%s", w.Body.String())
	}
	words, _ := got["words"].([]any)
	if len(words) != 1 || words[0] != "Acme" {
		t.Fatalf("words = %#v, want normalized case-insensitive dedupe", got["words"])
	}

	saved, err := config.ReadConfigFile(path)
	if err != nil || !strings.Contains(string(saved), "sanitize:") {
		t.Fatalf("saved=%s err=%v", saved, err)
	}
}

func TestSanitizeConfigRejectsBadRule(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := t.TempDir() + "/config.yaml"
	h := NewHandler(&config.Config{}, path, nil)
	r := gin.New()
	r.PUT("/sanitize", h.PutSanitize)

	body := `{"enabled":true,"rules":[{"kind":"FOO","regex":"("}]}`
	req := httptest.NewRequest(http.MethodPut, "/sanitize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
