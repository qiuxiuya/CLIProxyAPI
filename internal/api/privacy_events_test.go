package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/privacy"
)

func TestPrivacyEventsMetadataOnly(t *testing.T) {
	privacyEvents.Lock()
	prev := privacyEvents.items
	privacyEvents.items = nil
	privacyEvents.Unlock()
	t.Cleanup(func() { privacyEvents.Lock(); privacyEvents.items = prev; privacyEvents.Unlock() })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	recordPrivacyEvent(c, "chat", privacy.Report{Status: "complete", Counts: map[string]int{"private_person": 2}}, "")
	router := gin.New()
	router.GET("/events", func(ctx *gin.Context) { ListPrivacyEvents(ctx) })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || !containsAll(body, `"private_person":2`, `"protocol":"chat"`, `"scan":"complete"`) || containsAny(body, "张伟", "original", "content") {
		t.Fatal(body)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
func containsAny(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
