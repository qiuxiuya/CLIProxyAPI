package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
)

func testSanitizeEngine(cfg *config.Config) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	server := &Server{cfg: cfg}
	engine.Use(server.sanitizeMiddleware())
	return engine
}

func TestSanitizeMiddlewareMasksRequestAndRestoresResponse(t *testing.T) {
	const email = "jeremy.zhou@gmail.com"
	engine := testSanitizeEngine(&config.Config{Sanitize: config.SanitizeConfig{Enabled: true, Secrets: true, Personal: true}})

	var seenRequest string
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		body, errRead := io.ReadAll(c.Request.Body)
		if errRead != nil {
			t.Fatalf("read body: %v", errRead)
		}
		seenRequest = string(body)
		_, _ = c.Writer.Write(body)
	})

	requestBody := `{"model":"gpt-5","messages":[{"role":"user","content":"mail me at ` + email + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)

	if strings.Contains(seenRequest, email) {
		t.Fatalf("upstream request leaked email: %s", seenRequest)
	}
	if !strings.Contains(seenRequest, "{{EMAIL_") {
		t.Fatalf("upstream request lacks placeholder: %s", seenRequest)
	}
	if !strings.Contains(recorder.Body.String(), email) {
		t.Fatalf("response was not restored: %s", recorder.Body.String())
	}
}

func TestSanitizeMiddlewareBlocksWhenConfigured(t *testing.T) {
	engine := testSanitizeEngine(&config.Config{Sanitize: config.SanitizeConfig{
		Enabled: true, Secrets: true,
		Actions: map[string]string{"API_KEY": redact.Block},
	}})
	called := false
	engine.POST("/v1/chat/completions", func(c *gin.Context) { called = true })

	body := `{"model":"gpt-5","messages":[{"role":"user","content":"key sk-proj-abcdEFGH1234ijklMNOP5678qrst"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)

	if called || recorder.Code != http.StatusBadRequest {
		t.Fatalf("called=%v status=%d", called, recorder.Code)
	}
}

func TestSanitizeMiddlewareRestoresStreamChunks(t *testing.T) {
	engine := testSanitizeEngine(&config.Config{Sanitize: config.SanitizeConfig{Enabled: true, Personal: true}})
	const phone = "13800138000"
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		masked, _ := redact.MaskJSON(body, redact.Options{Personal: true})
		start := strings.Index(string(masked), "{{PHONE_")
		end := strings.Index(string(masked)[start:], "}}") + start + 2
		token := string(masked)[start:end]
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"call " + token[:9] + "\"}}]}\n\n")
		_, _ = c.Writer.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"" + token[9:] + "\"}}]}\n\n")
		_, _ = c.Writer.WriteString("data: [DONE]\n\n")
	})

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"phone `+phone+`"}]}`))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)

	if strings.Contains(recorder.Body.String(), "{{PHONE_") {
		t.Fatalf("stream placeholder was not restored: %s", recorder.Body.String())
	}
	if strings.Count(recorder.Body.String(), phone) != 1 {
		t.Fatalf("restored phone count != 1: %s", recorder.Body.String())
	}
}

func TestSanitizeMiddlewarePassesThroughNonJSONByDefault(t *testing.T) {
	engine := testSanitizeEngine(&config.Config{Sanitize: config.SanitizeConfig{Enabled: true, Secrets: true}})
	called := false
	engine.POST("/v1/audio/speech", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		called = true
		_, _ = c.Writer.Write(body)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", bytes.NewReader([]byte("sk-proj-abcdEFGH1234ijklMNOP5678qrst")))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	if !called || recorder.Code != http.StatusOK {
		t.Fatalf("called=%v status=%d", called, recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "sk-proj-") {
		t.Fatalf("non-JSON body should pass through by default: %s", recorder.Body.String())
	}
}

func TestSanitizeMiddlewareStrictRejectsNonJSON(t *testing.T) {
	engine := testSanitizeEngine(&config.Config{Sanitize: config.SanitizeConfig{Enabled: true, Secrets: true, Strict: true}})
	called := false
	engine.POST("/v1/audio/speech", func(c *gin.Context) { called = true })
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", bytes.NewReader([]byte("x")))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	if called || recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("called=%v status=%d", called, recorder.Code)
	}
}
