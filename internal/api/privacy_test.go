package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/privacy"
)

func TestPrivacyDegradesByDefault(t *testing.T) {
	for name, detect := range map[string]privacy.Detector{
		"missing": nil,
		"partial": func(context.Context, []string) ([][]privacy.Span, error) { return [][]privacy.Span{{}}, nil },
		"timeout": func(ctx context.Context, _ []string) ([][]privacy.Span, error) { <-ctx.Done(); return nil, ctx.Err() },
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			g := privacy.New(privacy.Config{TimeoutMS: 10}, detect)
			router := gin.New()
			router.POST("/", func(c *gin.Context) { c.Set(privacyKey, policy{g, "chat"}) }, protectModelRequest, func(c *gin.Context) { calls++ })
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"messages":[{"content":"a"},{"content":"b"}]}`)))
			if calls != 1 || w.Code != 200 || w.Header().Get("X-Privacy-Scan") != "incomplete" {
				t.Fatal(w.Code, calls)
			}
		})
	}
}

func TestPrivacyStrictModeFailsClosed(t *testing.T) {
	calls := 0
	g := privacy.New(privacy.Config{Strict: true, TimeoutMS: 10}, nil)
	router := gin.New()
	router.POST("/", func(c *gin.Context) { c.Set(privacyKey, policy{g, "chat"}) }, protectModelRequest, func(c *gin.Context) { calls++ })
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"messages":[{"content":"a"}]}`)))
	if calls != 0 || w.Code != 503 || w.Header().Get("X-Privacy-Scan") != "rejected" {
		t.Fatal(w.Code, calls, w.Header().Get("X-Privacy-Scan"))
	}
}

type privacyExecutor struct {
	codexSearchCaptureExecutor
	attempts []string
	unsafe   bool
}
type transient struct{}

func (transient) Error() string   { return "unavailable" }
func (transient) StatusCode() int { return 503 }
func (e *privacyExecutor) Execute(ctx context.Context, a *auth.Auth, req executor.Request, opts executor.Options) (executor.Response, error) {
	e.attempts = append(e.attempts, a.ID)
	token := ojson.GetBytes(req.Payload, "messages.0.content").Str
	if !logging.PrivateRequest(ctx) || strings.Contains(string(opts.OriginalRequest), "canary") || strings.Contains(string(req.Payload), "canary") || !strings.HasPrefix(token, "[P_") {
		e.unsafe = true
	}
	if len(e.attempts) == 1 {
		return executor.Response{}, transient{}
	}
	return executor.Response{Payload: []byte(fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, token))}, nil
}
func TestPrivacySSEWriter(t *testing.T) {
	g := privacy.New(privacy.Config{Keywords: []string{"张伟"}, Restore: true}, func(context.Context, []string) ([][]privacy.Span, error) {
		return [][]privacy.Span{{}}, nil
	})
	router := gin.New()
	router.POST("/stream", func(c *gin.Context) { c.Set(privacyKey, policy{g, "chat"}); c.Set("userApiKey", "test") }, protectModelRequest, func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		bodyBytes, _ := c.Get(gin.BodyBytesKey)
		token := ojson.GetBytes(bodyBytes.([]byte), "messages.0.content").Str
		_, _ = c.Writer.WriteString("data: {\"id\":\"tool-a\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"" + token[:9] + "\"}}]}}]}\n\n")
		_, _ = c.Writer.WriteString("data: {\"id\":\"tool-b\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"" + token[9:] + "\"}}]}}]}\n\n")
		_, _ = c.Writer.WriteString("data: {\"id\":\"tool-a\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"" + token[9:] + "\"}}]}}]}\n\n")
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/stream", strings.NewReader(`{"messages":[{"content":"张伟"}]}`)))
	if strings.Count(w.Body.String(), `"arguments":"张伟"`) != 1 {
		t.Fatalf("split tool stream output = %s", w.Body.String())
	}
}
func TestPrivacyRetry(t *testing.T) {
	cfg := &config.Config{Privacy: privacy.Config{Enabled: true, AllowDegraded: true, Restore: true, Keywords: []string{"canary"}}}
	cfg.APIKeys = []string{"test-key"}
	cfg.RequestLog = true
	server := newTestServerWithConfig(t, cfg)
	e := &privacyExecutor{}
	manager := server.handlers.AuthManager
	manager.RegisterExecutor(e)
	for _, id := range []string{"privacy-a", "privacy-b"} {
		registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "gpt-5.6-luna"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
		if _, err := manager.Register(t.Context(), &auth.Auth{ID: id, Provider: "codex", Status: auth.StatusActive, Metadata: map[string]any{"access_token": id}}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		server.engine.ServeHTTP(w, req)
		return w
	}
	// Unsupported endpoints and invalid payloads pass through (to the handler /
	// upstream) instead of being rejected by the privacy layer.
	_ = send("/v1/audio/speech", `{}`)
	w := send("/v1/chat/completions", `{"model":"gpt-5.6-luna","messages":[{"role":"user","content":"canary"}]}`)
	if w.Code != 200 || len(e.attempts) != 2 || e.attempts[0] == e.attempts[1] || e.unsafe || !strings.Contains(w.Body.String(), "canary") || w.Header().Get("X-Privacy-Scan") != "incomplete" {
		t.Fatalf("status=%d attempts=%v unsafe=%t body=%s", w.Code, e.attempts, e.unsafe, w.Body.String())
	}
}

func TestPrivacyNonJSONPassesThroughByDefault(t *testing.T) {
	g := privacy.New(privacy.Config{Keywords: []string{"secret"}}, func(context.Context, []string) ([][]privacy.Span, error) {
		return [][]privacy.Span{{}}, nil
	})
	calls := 0
	router := gin.New()
	router.POST("/upload", func(c *gin.Context) { c.Set(privacyKey, policy{g, "chat"}) }, protectModelRequest, func(c *gin.Context) { calls++ })
	req := httptest.NewRequest("POST", "/upload", strings.NewReader("secret"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if calls != 1 || w.Code != 200 {
		t.Fatal(calls, w.Code)
	}

	strict := privacy.New(privacy.Config{Strict: true}, func(context.Context, []string) ([][]privacy.Span, error) {
		return [][]privacy.Span{{}}, nil
	})
	calls = 0
	router = gin.New()
	router.POST("/upload", func(c *gin.Context) { c.Set(privacyKey, policy{strict, "chat"}) }, protectModelRequest, func(c *gin.Context) { calls++ })
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if calls != 0 || w.Code != 415 {
		t.Fatal(calls, w.Code)
	}
}
