package builtin

import (
	"context"

	"github.com/MoeForge/moego/ojson"
	codexclaude "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/claude"
	codexgemini "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/gemini"
	codexchat "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/codex/openai/chat-completions"
	translatorcommon "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/common"
	interactionsresponses "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/openai/interactions/responses"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

// ResponsesRegistryOptions configures standard OpenAI Responses translations.
type ResponsesRegistryOptions struct {
	// CompatMode preserves Claude thinking blocks with empty or unknown-format
	// signatures for compatibility upstreams.
	CompatMode bool
	// UseDefaultPluginHooks delegates request and response normalization to the
	// registry's installed plugin hooks, matching the default registry behavior.
	UseDefaultPluginHooks bool
}

// NewResponsesRegistry returns translators to the standard OpenAI Responses
// API, without Codex defaults.
//
// The returned registry is independent of builtin.Registry() and registers
// Claude Messages, OpenAI Chat Completions, Gemini, and Interactions
// request/response translators for FormatOpenAIResponse without modifying
// global registrations.
func NewResponsesRegistry() *sdktranslator.Registry {
	return NewResponsesRegistryWithOptions(ResponsesRegistryOptions{})
}

// NewResponsesRegistryWithOptions returns standard Responses translators with
// explicit compatibility options.
//
// The returned registry is independent of builtin.Registry() and never
// modifies global registrations.
func NewResponsesRegistryWithOptions(opts ResponsesRegistryOptions) *sdktranslator.Registry {
	var r *sdktranslator.Registry
	if opts.UseDefaultPluginHooks {
		r = sdktranslator.NewRegistryWithDefaultPluginHooks()
	} else {
		r = sdktranslator.NewRegistry()
	}
	for _, pair := range []struct {
		source     sdktranslator.Format
		request    sdktranslator.RequestTransform
		stream     sdktranslator.ResponseStreamTransform
		nonStream  sdktranslator.ResponseNonStreamTransform
		tokenCount sdktranslator.ResponseTokenCountTransform
	}{
		{
			source:    sdktranslator.FormatOpenAI,
			request:   codexchat.ConvertOpenAIRequestToResponses,
			stream:    codexchat.ConvertCodexResponseToOpenAI,
			nonStream: codexchat.ConvertCodexResponseToOpenAINonStream,
		},
		{
			source:     sdktranslator.FormatClaude,
			request:    codexclaude.ConvertClaudeRequestToResponses,
			stream:     codexclaude.ConvertCodexResponseToClaude,
			nonStream:  codexclaude.ConvertCodexResponseToClaudeNonStream,
			tokenCount: codexclaude.ClaudeTokenCount,
		},
		{
			source:     sdktranslator.FormatGemini,
			request:    codexgemini.ConvertGeminiRequestToResponses,
			stream:     codexgemini.ConvertCodexResponseToGemini,
			nonStream:  codexgemini.ConvertCodexResponseToGeminiNonStream,
			tokenCount: codexgemini.GeminiTokenCount,
		},
	} {
		r.Register(
			pair.source,
			sdktranslator.FormatOpenAIResponse,
			pair.request,
			sdktranslator.ResponseTransform{
				Stream: pair.stream,
				NonStream: func(ctx context.Context, model string, original, request, response []byte, state *any) []byte {
					return pair.nonStream(ctx, model, original, request, normalizeResponsesNonStream(response), state)
				},
				TokenCount: pair.tokenCount,
			},
		)
	}
	if opts.CompatMode {
		r.RegisterRequestEnvelope(
			sdktranslator.FormatClaude,
			sdktranslator.FormatOpenAIResponse,
			func(ctx context.Context, req sdktranslator.RequestEnvelope) sdktranslator.RequestEnvelope {
				req.Body, req.Err = codexclaude.ConvertClaudeRequestToResponsesWithCompatContext(ctx, req.Model, req.Body, req.Stream)
				return req
			},
		)
	}
	// Interactions non-stream responses are flat OpenAI Responses objects, so
	// the registry forwards them without wrapping into a terminal event.
	r.Register(
		sdktranslator.FormatInteractions,
		sdktranslator.FormatOpenAIResponse,
		interactionsresponses.ConvertInteractionsRequestToOpenAIResponses,
		sdktranslator.ResponseTransform{
			Stream:    interactionsresponses.ConvertOpenAIResponsesResponseToInteractions,
			NonStream: interactionsresponses.ConvertOpenAIResponsesResponseToInteractionsNonStream,
		},
	)
	return r
}

func normalizeResponsesNonStream(response []byte) []byte {
	if ojson.GetBytesNoCopy(response, "type").String() != "" {
		return response
	}
	return translatorcommon.WrapResponsesTerminalEvent(response)
}
