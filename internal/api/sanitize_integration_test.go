package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/MoeForge/moego/ojson"
	proxyconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type sanitizeCaptureExecutor struct {
	codexSearchCaptureExecutor
	mu        sync.Mutex
	payloads  []string
	originals []string
}

func (e *sanitizeCaptureExecutor) Identifier() string { return "codex" }

func (e *sanitizeCaptureExecutor) Execute(_ context.Context, _ *auth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (coreexecutor.Response, error) {
	e.mu.Lock()
	e.payloads = append(e.payloads, string(req.Payload))
	e.originals = append(e.originals, string(opts.OriginalRequest))
	e.mu.Unlock()
	return coreexecutor.Response{Payload: []byte(`{"id":"r1","choices":[{"message":{"role":"assistant","content":"ok"}}]}`)}, nil
}

func (e *sanitizeCaptureExecutor) ExecuteStream(context.Context, *auth.Auth, coreexecutor.Request, coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	return nil, nil
}

func (e *sanitizeCaptureExecutor) Refresh(_ context.Context, a *auth.Auth) (*auth.Auth, error) {
	return a, nil
}

func (e *sanitizeCaptureExecutor) CountTokens(context.Context, *auth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}

func TestSanitizeEndToEndThroughAuthManager(t *testing.T) {
	cfg := &proxyconfig.Config{
		SDKConfig: sdkconfig.SDKConfig{APIKeys: []string{"test-key"}},
		Sanitize:  proxyconfig.SanitizeConfig{Enabled: true, Secrets: true, Personal: true},
	}
	server := newTestServerWithConfig(t, cfg)
	exec := &sanitizeCaptureExecutor{}
	server.handlers.AuthManager.RegisterExecutor(exec)

	cred := &auth.Auth{
		ID:       "sanitize-auth",
		Provider: "codex",
		Status:   auth.StatusActive,
		Metadata: map[string]any{"access_token": "token-a"},
	}
	if _, err := server.handlers.AuthManager.Register(context.Background(), cred); err != nil {
		t.Fatalf("register auth: %v", err)
	}
	registry.GetGlobalRegistry().RegisterClient(cred.ID, cred.Provider, []*registry.ModelInfo{{ID: "gpt-5.6-luna"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(cred.ID) })

	const email = "jeremy.zhou@gmail.com"
	body := `{"model":"gpt-5.6-luna","messages":[{"role":"user","content":"mail ` + email + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	server.engine.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	if len(exec.payloads) == 0 {
		t.Fatal("executor was not called")
	}
	sent := exec.payloads[0]
	if strings.Contains(sent, email) || !strings.Contains(sent, "{{EMAIL_") {
		t.Fatalf("upstream payload was not masked: %s", sent)
	}
	if !strings.Contains(string(ojson.GetBytes([]byte(sent), "messages.0.content").Str), "{{EMAIL_") {
		t.Fatalf("messages.0.content was not masked: %s", sent)
	}
	for _, original := range exec.originals {
		if strings.Contains(original, email) {
			t.Fatalf("OriginalRequest leaked email: %s", original)
		}
	}
}
