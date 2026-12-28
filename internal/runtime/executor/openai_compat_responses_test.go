package executor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func newResponsesCompatTestExecutor(t *testing.T, reply string, contentType string, pathCh chan<- string, bodyCh chan<- []byte) (*OpenAICompatExecutor, *cliproxyauth.Auth) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pathCh != nil {
			pathCh <- r.URL.Path
		}
		body, _ := io.ReadAll(r.Body)
		if bodyCh != nil {
			bodyCh <- body
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(server.Close)
	exec := NewOpenAICompatExecutor("openai-compatibility", &config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{{
			Name:     "compat",
			Response: true,
		}},
	})
	auth := &cliproxyauth.Auth{
		Provider: "openai-compatibility",
		Attributes: map[string]string{
			"base_url":     server.URL + "/v1",
			"api_key":      "test",
			"compat_name":  "compat",
			"provider_key": "compat",
		},
	}
	return exec, auth
}

func TestOpenAICompatResponseFlagNonStreamUsesResponsesUpstream(t *testing.T) {
	pathCh := make(chan string, 1)
	bodyCh := make(chan []byte, 1)
	reply := `{"id":"resp_1","object":"response","status":"completed","model":"resp-model","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
	exec, auth := newResponsesCompatTestExecutor(t, reply, "application/json", pathCh, bodyCh)

	req := []byte(`{"model":"alias-model","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	resp, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{Model: "alias-model", Payload: req}, cliproxyexecutor.Options{
		SourceFormat:    sdktranslator.FormatOpenAI,
		ResponseFormat:  sdktranslator.FormatOpenAI,
		OriginalRequest: req,
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if got := <-pathCh; got != "/v1/responses" {
		t.Fatalf("upstream path = %q, want /v1/responses", got)
	}
	upstream := <-bodyCh
	if !ojson.GetBytes(upstream, "input").Exists() {
		t.Fatalf("upstream body missing input: %s", upstream)
	}
	if ojson.GetBytes(upstream, "messages").Exists() {
		t.Fatalf("upstream body unexpectedly kept messages: %s", upstream)
	}
	if ojson.GetBytes(upstream, "store").Exists() || ojson.GetBytes(upstream, "include").Exists() {
		t.Fatalf("standard Responses request unexpectedly gained Codex defaults: %s", upstream)
	}
	if got := ojson.GetBytes(resp.Payload, "choices.0.message.content").String(); got != "hello" {
		t.Fatalf("downstream content = %q, want hello; payload=%s", got, resp.Payload)
	}
}

func TestOpenAICompatResponseFlagStreamUsesResponsesUpstreamAndTranslatesBack(t *testing.T) {
	pathCh := make(chan string, 1)
	bodyCh := make(chan []byte, 1)
	reply := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"resp-model","status":"in_progress"}}`,
		"",
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_1","model":"resp-model","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`,
		"",
	}, "\n")
	exec, auth := newResponsesCompatTestExecutor(t, reply, "text/event-stream", pathCh, bodyCh)

	req := []byte(`{"model":"alias-model","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	result, err := exec.ExecuteStream(context.Background(), auth, cliproxyexecutor.Request{Model: "alias-model", Payload: req}, cliproxyexecutor.Options{
		SourceFormat:    sdktranslator.FormatOpenAI,
		ResponseFormat:  sdktranslator.FormatOpenAI,
		OriginalRequest: req,
		Stream:          true,
	})
	if err != nil {
		t.Fatalf("ExecuteStream error: %v", err)
	}
	var output strings.Builder
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream error: %v", chunk.Err)
		}
		output.Write(chunk.Payload)
	}
	if got := <-pathCh; got != "/v1/responses" {
		t.Fatalf("upstream path = %q, want /v1/responses", got)
	}
	upstream := <-bodyCh
	if ojson.GetBytes(upstream, "stream").Bool() != true {
		t.Fatalf("upstream stream = %s, want true", ojson.GetBytes(upstream, "stream").Raw)
	}
	if !strings.Contains(output.String(), "chat.completion.chunk") || !strings.Contains(output.String(), `"content":"hello"`) {
		t.Fatalf("downstream stream missing chat chunk: %s", output.String())
	}
}

func TestOpenAICompatResponseFlagClaudeAndGeminiClients(t *testing.T) {
	cases := []struct {
		name       string
		source     sdktranslator.Format
		request    string
		wantOutput string
	}{
		{
			name:       "claude",
			source:     sdktranslator.FormatClaude,
			request:    `{"model":"alias-model","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
			wantOutput: `"type":"message"`,
		},
		{
			name:       "gemini",
			source:     sdktranslator.FormatGemini,
			request:    `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			wantOutput: `"candidates"`,
		},
		{
			name:       "interactions",
			source:     sdktranslator.FormatInteractions,
			request:    `{"model":"alias-model","input":[{"type":"user_input","content":[{"type":"text","text":"hi"}]}]}`,
			wantOutput: `"object":"interaction"`,
		},
	}
	reply := `{"id":"resp_1","object":"response","status":"completed","model":"resp-model","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pathCh := make(chan string, 1)
			bodyCh := make(chan []byte, 1)
			exec, auth := newResponsesCompatTestExecutor(t, reply, "application/json", pathCh, bodyCh)
			resp, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{
				Model:   "alias-model",
				Payload: []byte(tc.request),
			}, cliproxyexecutor.Options{
				SourceFormat:    tc.source,
				ResponseFormat:  tc.source,
				OriginalRequest: []byte(tc.request),
			})
			if err != nil {
				t.Fatalf("Execute error: %v", err)
			}
			if got := <-pathCh; got != "/v1/responses" {
				t.Fatalf("upstream path = %q, want /v1/responses", got)
			}
			<-bodyCh
			if !strings.Contains(string(resp.Payload), tc.wantOutput) {
				t.Fatalf("translated payload = %s, want substring %s", resp.Payload, tc.wantOutput)
			}
		})
	}
}

func TestOpenAICompatResponseFlagModelLevelOverride(t *testing.T) {
	pathCh := make(chan string, 1)
	bodyCh := make(chan []byte, 1)
	reply := `{"id":"resp_1","object":"response","status":"completed","model":"resp-model","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathCh <- r.URL.Path
		body, _ := io.ReadAll(r.Body)
		bodyCh <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	exec := NewOpenAICompatExecutor("openai-compatibility", &config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{{
			Name: "compat",
			Models: []config.OpenAICompatibilityModel{
				{Name: "upstream-responses", Alias: "alias-responses", Response: true},
				{Name: "upstream-chat", Alias: "alias-chat"},
			},
		}},
	})
	auth := &cliproxyauth.Auth{Provider: "openai-compatibility", Attributes: map[string]string{
		"base_url": server.URL + "/v1", "api_key": "test", "compat_name": "compat", "provider_key": "compat",
	}}
	req := []byte(`{"model":"alias-responses","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	if _, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{Model: "alias-responses", Payload: req}, cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI, OriginalRequest: req,
	}); err != nil {
		t.Fatalf("Execute(responses model) error: %v", err)
	}
	if got := <-pathCh; got != "/v1/responses" {
		t.Fatalf("responses model upstream path = %q, want /v1/responses", got)
	}
	<-bodyCh

	chatReply := `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`
	chatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathCh <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, chatReply)
	}))
	defer chatServer.Close()
	auth.Attributes["base_url"] = chatServer.URL + "/v1"
	chatReq := []byte(`{"model":"alias-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	if _, err := exec.Execute(context.Background(), auth, cliproxyexecutor.Request{Model: "alias-chat", Payload: chatReq}, cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI, OriginalRequest: chatReq,
	}); err != nil {
		t.Fatalf("Execute(chat model) error: %v", err)
	}
	if got := <-pathCh; got != "/v1/chat/completions" {
		t.Fatalf("chat model upstream path = %q, want /v1/chat/completions", got)
	}
}

func TestOpenAICompatResponseFlagCountTokens(t *testing.T) {
	exec := NewOpenAICompatExecutor("openai-compatibility", &config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{{Name: "compat", Response: true}},
	})
	auth := &cliproxyauth.Auth{Provider: "openai-compatibility", Attributes: map[string]string{
		"base_url": "http://example.invalid/v1", "compat_name": "compat", "provider_key": "compat",
	}}
	req := []byte(`{"model":"alias-model","messages":[{"role":"user","content":"hello world"}]}`)
	resp, err := exec.CountTokens(context.Background(), auth, cliproxyexecutor.Request{Model: "alias-model", Payload: req}, cliproxyexecutor.Options{
		SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI, OriginalRequest: req,
	})
	if err != nil {
		t.Fatalf("CountTokens error: %v", err)
	}
	if got := ojson.GetBytes(resp.Payload, "usage.prompt_tokens").Int(); got <= 0 {
		t.Fatalf("prompt_tokens = %d, want > 0; payload=%s", got, resp.Payload)
	}
}
