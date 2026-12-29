package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestPrivacyConfigHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := t.TempDir() + "/config.yaml"
	h := NewHandler(&config.Config{}, path, nil)
	r := gin.New()
	r.GET("/privacy", h.GetPrivacy)
	r.PUT("/privacy", h.PutPrivacy)
	body := `{"enabled":true,"maxBytes":4096,"concurrency":3,"timeoutMs":900,"keywords":["alpha"]}`
	req := httptest.NewRequest(http.MethodPut, "/privacy", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/privacy", nil))
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["enabled"] != true || got["concurrency"] != float64(3) {
		t.Fatalf("GET body=%s err=%v", w.Body.String(), err)
	}
	saved, err := config.ReadConfigFile(path)
	if err != nil || !strings.Contains(string(saved), "privacy:") {
		t.Fatalf("saved=%s err=%v", saved, err)
	}
}
