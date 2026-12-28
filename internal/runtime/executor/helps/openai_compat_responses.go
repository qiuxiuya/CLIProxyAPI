package helps

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/MoeForge/moego/ojson"
	multiagentv2 "github.com/router-for-me/CLIProxyAPI/v8/internal/client/codex/optimize-multi-agent-v2"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/translator/builtin"
)

var (
	standardResponsesRegistry       = sync.OnceValue(newStandardResponsesRegistry)
	standardResponsesCompatRegistry = sync.OnceValue(newStandardResponsesCompatRegistry)
)

func newStandardResponsesRegistry() *sdktranslator.Registry {
	return builtin.NewResponsesRegistryWithOptions(builtin.ResponsesRegistryOptions{UseDefaultPluginHooks: true})
}

func newStandardResponsesCompatRegistry() *sdktranslator.Registry {
	return builtin.NewResponsesRegistryWithOptions(builtin.ResponsesRegistryOptions{
		CompatMode:            true,
		UseDefaultPluginHooks: true,
	})
}

// StandardResponsesRegistry returns the shared standard OpenAI Responses
// translator registry used when an OpenAI-compatible provider forces the
// Responses API upstream.
func StandardResponsesRegistry(compatMode bool) *sdktranslator.Registry {
	if compatMode {
		return standardResponsesCompatRegistry()
	}
	return standardResponsesRegistry()
}

// ShouldUseResponsesAPIForModel reports whether the selected OpenAI-compatible
// provider or model forces the standard OpenAI Responses API upstream.
func ShouldUseResponsesAPIForModel(compat *config.OpenAICompatibility, upstreamModel, requestedModel string) bool {
	if compat == nil {
		return false
	}
	if compat.Response {
		return true
	}
	if enabled, matched := openAICompatibilityModelUsesResponses(compat.Models, upstreamModel); matched {
		return enabled
	}
	enabled, _ := openAICompatibilityModelUsesResponses(compat.Models, requestedModel)
	return enabled
}

func openAICompatibilityModelUsesResponses(models []config.OpenAICompatibilityModel, model string) (bool, bool) {
	model = normalizeOpenAICompatibilityModelName(model)
	if model == "" {
		return false, false
	}
	for i := range models {
		if strings.EqualFold(model, normalizeOpenAICompatibilityModelName(models[i].Name)) {
			return models[i].Response, true
		}
	}
	for i := range models {
		if strings.EqualFold(model, normalizeOpenAICompatibilityModelName(models[i].Alias)) {
			return models[i].Response, true
		}
	}
	return false, false
}

// TranslateRequestPairWithRegistryAndUpdateIntent translates the untouched
// baseline and the working payload through an explicit translator registry.
func TranslateRequestPairWithRegistryAndUpdateIntent(ctx context.Context, registry *sdktranslator.Registry, headers http.Header, cfg *config.Config, from, to sdktranslator.Format, model string, originalPayload, requestPayload []byte, stream, isCompat bool) (original, working []byte, updatesChanged bool, err error) {
	return translateRequestPair(originalPayload, requestPayload, func(payload []byte) ([]byte, bool, error) {
		return TranslateRequestWithRegistryAndUpdateIntent(ctx, registry, headers, cfg, from, to, model, payload, stream, isCompat)
	})
}

// TranslateRequestWithRegistryAndUpdateIntent applies client compatibility
// normalization and translates one request through an explicit registry.
func TranslateRequestWithRegistryAndUpdateIntent(ctx context.Context, registry *sdktranslator.Registry, headers http.Header, cfg *config.Config, from, to sdktranslator.Format, model string, payload []byte, stream, isCompat bool) ([]byte, bool, error) {
	payload = StripDisabledResponsesImageGenerationPayload(cfg, PayloadRequestPathFromContext(ctx), from, to, payload)
	extraUAs := codexExtraUserAgents(cfg)
	if IsCodexUserAgent(headers, extraUAs...) && !shouldSkipCodexToolIntegerNormalization("", to.String(), model) {
		payload = NormalizeCodexToolIntegerTypes(payload, headers, extraUAs...)
	}
	if from == sdktranslator.FormatOpenAIResponse && len(payload) > 0 {
		doc := ojson.NewDoc(payload)
		changed := RewriteCodexOrphanDelegationInputDoc(doc, ctx, headers, cfg)
		if to != sdktranslator.FormatCodex && to != sdktranslator.FormatOpenAIResponse {
			if multiagentv2.RewriteCodexMultiAgentV2InputDoc(doc, ctx, headers, cfg, isCompat) {
				changed = true
			}
		}
		if changed {
			payload = doc.Bytes()
		}
	}
	if registry == nil {
		registry = sdktranslator.Default()
	}
	env := registry.TranslateRequestEnvelope(ctx, from, to, sdktranslator.RequestEnvelope{
		Format: from,
		Model:  model,
		Stream: stream,
		Body:   payload,
	})
	return env.Body, env.ConfigurationUpdatesChanged, env.Err
}

// ApplyRequestThinkingDocContextWithRegistry applies request thinking onto doc
// in place while evaluating summary intent through the explicit registry.
func ApplyRequestThinkingDocContextWithRegistry(ctx context.Context, registry *sdktranslator.Registry, doc *ojson.Doc, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, fromFormat, toFormat, providerKey string, normalizedUpdatesChanged ...bool) error {
	if doc == nil {
		return nil
	}
	if registry == nil {
		registry = sdktranslator.Default()
	}
	originalSource := opts.OriginalRequest
	if len(originalSource) == 0 {
		originalSource = req.Payload
	}
	source := req.Payload
	if len(source) == 0 {
		source = opts.OriginalRequest
	}
	summaryConfig := translatedRequestSummaryConfigDoc(registry, doc, req.Payload, originalSource, req.Model, fromFormat, toFormat)
	if modelInfo, ok := cliproxyauth.ResolvedModelInfo(req); ok {
		_, err := thinking.ApplyThinkingWithModelInfoAndSummaryDocWithInputItemsContext(ctx, doc, nil, source, req.Model, fromFormat, toFormat, providerKey, modelInfo, summaryConfig, normalizedUpdatesChanged...)
		return err
	}
	_, err := thinking.ApplyThinkingWithFallbackModelInfoAndSummaryDocWithInputItemsContext(ctx, doc, nil, source, req.Model, fromFormat, toFormat, providerKey, nil, summaryConfig, normalizedUpdatesChanged...)
	return err
}

// TranslateStreamWithRegistry translates a stream chunk through an explicit
// translator registry and finalizes translated Claude input usage.
func TranslateStreamWithRegistry(
	ctx context.Context,
	registry *sdktranslator.Registry,
	upstreamFormat, responseFormat sdktranslator.Format,
	model string,
	originalRequestRawJSON, requestRawJSON, rawJSON []byte,
	param *any,
	state *ClaudeInputTokenState,
) [][]byte {
	if registry == nil {
		registry = sdktranslator.Default()
	}
	chunks := registry.TranslateStream(
		ctx,
		upstreamFormat,
		responseFormat,
		model,
		originalRequestRawJSON,
		requestRawJSON,
		rawJSON,
		param,
	)
	return state.FinalizeTranslatedUsage(ctx, responseFormat, chunks, param)
}

// TranslateNonStreamWithRegistry translates a non-streaming response through
// an explicit translator registry.
func TranslateNonStreamWithRegistry(
	ctx context.Context,
	registry *sdktranslator.Registry,
	upstreamFormat, responseFormat sdktranslator.Format,
	model string,
	originalRequestRawJSON, requestRawJSON, rawJSON []byte,
	param *any,
) []byte {
	if registry == nil {
		registry = sdktranslator.Default()
	}
	return registry.TranslateNonStream(
		ctx,
		upstreamFormat,
		responseFormat,
		model,
		originalRequestRawJSON,
		requestRawJSON,
		rawJSON,
		param,
	)
}

// TranslateTokenCountWithRegistry translates a token count through an explicit
// translator registry.
func TranslateTokenCountWithRegistry(
	ctx context.Context,
	registry *sdktranslator.Registry,
	upstreamFormat, responseFormat sdktranslator.Format,
	count int64,
	rawJSON []byte,
) []byte {
	if registry == nil {
		registry = sdktranslator.Default()
	}
	return registry.TranslateTokenCount(ctx, upstreamFormat, responseFormat, count, rawJSON)
}
