package executor

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

type openAICompatResponsesPrepared struct {
	baseModel          string
	from               sdktranslator.Format
	responseFormat     sdktranslator.Format
	originalPayload    []byte
	originalTranslated []byte
	translated         []byte
	registry           *sdktranslator.Registry
	applyPatch         *helps.ApplyPatchResponsesState
}

// prepareResponsesAPIRequest builds the standard OpenAI Responses API upstream
// payload for any downstream client protocol.
func (e *OpenAICompatExecutor) prepareResponsesAPIRequest(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	req cliproxyexecutor.Request,
	opts cliproxyexecutor.Options,
	compat *config.OpenAICompatibility,
	baseURL string,
	baseModel string,
	stream bool,
) (*openAICompatResponsesPrepared, error) {
	from := opts.SourceFormat
	responseFormat := cliproxyexecutor.ResponseFormatOrSource(opts)
	to := sdktranslator.FormatOpenAIResponse
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	isCompat := helps.APIKeyModelIsCompat(req)
	registry := helps.StandardResponsesRegistry(isCompat)
	targetModel := resolveResponsesSignatureTargetModel(baseModel, req, opts)
	originalTranslated, translated, updatesChanged, err := helps.TranslateRequestPairWithRegistryAndUpdateIntent(
		ctx, registry, opts.Headers, e.cfg, from, to, targetModel, originalPayload, req.Payload, stream, isCompat,
	)
	if err != nil {
		return nil, err
	}
	originalTranslated = helps.SetStringIfDifferent(originalTranslated, "model", baseModel)
	doc := ojson.NewDoc(translated)
	helps.SetStringIfDifferentDoc(doc, "model", baseModel)

	if err = helps.ApplyRequestThinkingDocContextWithRegistry(
		ctx, registry, doc, req, opts, from.String(), to.String(), e.Identifier(), updatesChanged,
	); err != nil {
		return nil, err
	}

	if from == sdktranslator.FormatOpenAIResponse || from == sdktranslator.FormatCodex {
		sanitizeOpenAIResponsesReasoningEncryptedContentWithCompatModelAndBaseURLDoc(
			ctx, "openai compat executor", doc, isCompat, targetModel, baseURL,
		)
	}

	applyPatch := helps.NewApplyPatchResponsesState(from, originalPayload, originalTranslated)
	if errNormalize := helps.NormalizeApplyPatchResponsesRequestDoc(doc, originalPayload); errNormalize != nil {
		return nil, errNormalize
	}

	helps.SetBoolIfDifferentDoc(doc, "stream", stream)
	requestedModel := helps.PayloadRequestedModel(opts, req.Model)
	requestPath := helps.PayloadRequestPath(opts)
	if err = e.applyPromptCacheKeyWithCompatDoc(ctx, auth, compat, from, baseModel, req, opts, doc); err != nil {
		return nil, err
	}
	helps.ApplyPayloadConfigWithRequestDoc(
		e.cfg, baseModel, to.String(), from.String(), "", doc, originalTranslated, requestedModel, requestPath, opts.Headers,
	)
	translated = doc.Bytes()
	return &openAICompatResponsesPrepared{
		baseModel:          baseModel,
		from:               from,
		responseFormat:     responseFormat,
		originalPayload:    originalPayload,
		originalTranslated: originalTranslated,
		translated:         translated,
		registry:           registry,
		applyPatch:         applyPatch,
	}, nil
}

func (e *OpenAICompatExecutor) executeResponsesAPINonStream(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	req cliproxyexecutor.Request,
	opts cliproxyexecutor.Options,
	baseURL, apiKey string,
	compat *config.OpenAICompatibility,
	baseModel string,
) (resp cliproxyexecutor.Response, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)
	if baseURL == "" {
		return resp, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}
	prepared, err := e.prepareResponsesAPIRequest(ctx, auth, req, opts, compat, baseURL, baseModel, opts.Stream)
	if err != nil {
		return resp, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.translated, sdktranslator.FormatOpenAIResponse.String())

	url := strings.TrimSuffix(baseURL, "/") + "/responses"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(prepared.translated))
	if err != nil {
		return resp, err
	}
	e.prepareOpenAICompatResponsesHeaders(httpReq, auth, apiKey, opts.Headers, false)
	e.recordOpenAICompatResponsesRequest(ctx, auth, url, httpReq, prepared.translated)

	httpClient := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	httpClient = reporter.TrackHTTPClient(httpClient)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		return resp, err
	}
	defer func() {
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("openai compat executor: close response body error: %v", errClose)
		}
	}()
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		b, errRead := helps.ReadAllBounded(httpResp.Body, 0)
		helps.AppendAPIResponseChunk(ctx, e.cfg, b)
		if errRead != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		}
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), b))
		return resp, newOpenAICompatStatusError(httpResp.StatusCode, httpResp.Header, b)
	}
	body, errRead := helps.ReadAllBounded(httpResp.Body, 0)
	helps.AppendAPIResponseChunk(ctx, e.cfg, body)
	if errRead != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		return resp, errRead
	}
	reporter.ObserveResponseModel(body)

	terminalPayload, incomplete, errParse := openAICompatResponsesTerminalPayload(body, httpResp.Header.Get("Content-Type"))
	if errParse != nil {
		return resp, errParse
	}
	flat, terminal, errParse := e.transformOpenAICompatResponsesTerminal(ctx, prepared, terminalPayload)
	if errParse != nil {
		return resp, errParse
	}
	if terminal == "response.incomplete" {
		incomplete = true
	}

	var param any
	out := helps.TranslateNonStreamWithRegistry(
		ctx, prepared.registry, sdktranslator.FormatOpenAIResponse, prepared.responseFormat,
		req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, flat, &param,
	)
	if helps.ApplyPatchTranslationError(param) != nil {
		return resp, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
	}
	if len(out) == 0 {
		return resp, statusErr{code: http.StatusBadGateway, msg: "upstream returned an unexpected Responses payload"}
	}
	reporter.Publish(ctx, helps.ParseOpenAIUsage(flat))
	if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
		out = helps.EnsureResponsesUsageDetails(out)
	}
	return cliproxyexecutor.Response{
		Payload:    out,
		Incomplete: incomplete,
		Headers:    httpResp.Header.Clone(),
	}, nil
}

func (e *OpenAICompatExecutor) executeResponsesAPIStream(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	req cliproxyexecutor.Request,
	opts cliproxyexecutor.Options,
	baseURL, apiKey string,
	compat *config.OpenAICompatibility,
	baseModel string,
) (_ *cliproxyexecutor.StreamResult, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)
	if baseURL == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}
	prepared, err := e.prepareResponsesAPIRequest(ctx, auth, req, opts, compat, baseURL, baseModel, true)
	if err != nil {
		return nil, err
	}
	reporter.SetTranslatedReasoningEffort(prepared.translated, sdktranslator.FormatOpenAIResponse.String())

	url := strings.TrimSuffix(baseURL, "/") + "/responses"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(prepared.translated))
	if err != nil {
		return nil, err
	}
	e.prepareOpenAICompatResponsesHeaders(httpReq, auth, apiKey, opts.Headers, true)
	e.recordOpenAICompatResponsesRequest(ctx, auth, url, httpReq, prepared.translated)

	httpClient := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	httpClient = reporter.TrackHTTPClientRoundTripOnly(httpClient)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		return nil, err
	}
	helps.RecordAPIResponseMetadata(ctx, e.cfg, httpResp.StatusCode, httpResp.Header.Clone())
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		b, errRead := helps.ReadAllBounded(httpResp.Body, 0)
		helps.AppendAPIResponseChunk(ctx, e.cfg, b)
		if errRead != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, errRead)
		}
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", httpResp.StatusCode, helps.SummarizeErrorBody(httpResp.Header.Get("Content-Type"), b))
		if errClose := httpResp.Body.Close(); errClose != nil {
			log.Errorf("openai compat executor: close response body error: %v", errClose)
		}
		return nil, newOpenAICompatStatusError(httpResp.StatusCode, httpResp.Header, b)
	}

	out := make(chan cliproxyexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if errClose := httpResp.Body.Close(); errClose != nil {
				log.Errorf("openai compat executor: close response body error: %v", errClose)
			}
		}()
		scanner := bufio.NewScanner(httpResp.Body)
		scanner.Buffer(nil, 52_428_800) // 50MB
		claudeInputTokens := helps.NewClaudeInputTokenState(prepared.from, sdktranslator.FormatOpenAIResponse, prepared.responseFormat, prepared.originalPayload)
		var param any
		var streamUsage helps.StreamUsageBuffer
		var terminalDelivered bool
		var streamFailed bool
		var streamAborted bool
		var sawAnyFrame bool
		var emittedChunks int
		var eventName string
		var dataLines [][]byte
		defer func() {
			if streamFailed {
				reporter.EnsurePublished(ctx)
				return
			}
			if errCtx := ctx.Err(); (streamAborted || errCtx != nil) && !terminalDelivered {
				if errCtx == nil {
					errCtx = context.Canceled
				}
				if !streamUsage.PublishFailure(ctx, reporter, errCtx) {
					reporter.PublishFailure(ctx, errCtx)
				}
				reporter.EnsurePublished(ctx)
				return
			}
			streamUsage.Publish(ctx, reporter)
			reporter.EnsurePublished(ctx)
		}()

		publishStreamError := func(streamErr statusErr, containsPayload bool) {
			loggedErr := streamErr
			if containsPayload {
				loggedErr = statusErr{code: streamErr.code, msg: "upstream stream returned an error payload"}
			}
			helps.RecordAPIResponseError(ctx, e.cfg, loggedErr)
			if !streamUsage.PublishFailure(ctx, reporter, loggedErr) {
				reporter.PublishFailure(ctx, loggedErr)
			}
			select {
			case out <- cliproxyexecutor.StreamChunk{Err: streamErr}:
			case <-ctx.Done():
			}
			streamFailed = true
		}

		feedLine := func(line []byte, incomplete bool) bool {
			lines, errBridge := prepared.applyPatch.Stream(line)
			for _, outLine := range lines {
				if len(outLine) == 0 {
					continue
				}
				chunks := helps.TranslateStreamWithRegistry(
					ctx, prepared.registry, sdktranslator.FormatOpenAIResponse, prepared.responseFormat,
					req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, outLine, &param, claudeInputTokens,
				)
				for i := range chunks {
					if len(chunks[i]) == 0 {
						continue
					}
					select {
					case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i], Incomplete: incomplete}:
						emittedChunks++
					case <-ctx.Done():
						streamAborted = true
						return false
					}
				}
				if helps.ApplyPatchTranslationError(param) != nil {
					publishStreamError(statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}, false)
					return false
				}
			}
			if errBridge != nil {
				publishStreamError(statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}, false)
				return false
			}
			return true
		}

		flushFrame := func() bool {
			name := eventName
			eventName = ""
			lines := dataLines
			dataLines = nil
			if len(lines) == 0 {
				if openAICompatErrorEvent(name) {
					publishStreamError(statusErr{code: http.StatusBadGateway, msg: "upstream error event ended without data"}, false)
					return true
				}
				return false
			}
			payload := bytes.TrimSpace(bytes.Join(lines, []byte("\n")))
			if bytes.Equal(payload, []byte("[DONE]")) {
				return false
			}
			if !json.Valid(payload) {
				publishStreamError(statusErr{code: http.StatusBadGateway, msg: "upstream stream ended with incomplete SSE data frame"}, false)
				return true
			}
			normalized := openAICompatNormalizeResponsesEvent(payload, name)
			if streamErr, isError := openAICompatStreamDataError(normalized, name); isError {
				publishStreamError(streamErr, true)
				return true
			}
			sawAnyFrame = true
			helps.ObserveResponsesTokenEvent(reporter, normalized)
			eventType := ojson.GetBytesNoCopy(normalized, "type").String()
			switch eventType {
			case "response.output_item.done", "response.completed", "response.incomplete", "response.done":
				streamUsage.ObserveResponsesStream(normalized)
			}
			terminal := eventType == "response.completed" || eventType == "response.incomplete"
			incomplete := eventType == "response.incomplete"
			eventLineName := name
			if eventLineName == "response.done" || (eventLineName == "" && eventType != "" && isOpenAICompatResponsesTerminalType(eventType)) {
				eventLineName = eventType
			}
			if eventLineName != "" {
				if !feedLine([]byte("event: "+eventLineName+"\n"), incomplete) {
					return true
				}
			}
			beforeEmitted := emittedChunks
			dataFrame := append([]byte("data: "), normalized...)
			dataFrame = append(dataFrame, '\n', '\n')
			if !feedLine(dataFrame, incomplete) {
				return true
			}
			if terminal {
				if incomplete && emittedChunks == beforeEmitted && terminalDelivered == false {
					select {
					case out <- cliproxyexecutor.StreamChunk{Incomplete: true}:
					case <-ctx.Done():
						streamAborted = true
					}
				}
				terminalDelivered = true
				return true
			}
			return false
		}

	scanLoop:
		for scanner.Scan() {
			line := scanner.Bytes()
			helps.AppendAPIResponseChunk(ctx, e.cfg, line)
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) == 0 {
				if flushFrame() {
					break scanLoop
				}
				continue
			}
			if bytes.HasPrefix(trimmed, []byte("data:")) {
				dataLines = append(dataLines, bytes.Clone(bytes.TrimSpace(trimmed[len("data:"):])))
				continue
			}
			if bytes.HasPrefix(trimmed, []byte("event:")) {
				eventName = strings.TrimSpace(string(trimmed[len("event:"):]))
				continue
			}
			if bytes.HasPrefix(trimmed, []byte(":")) || bytes.HasPrefix(trimmed, []byte("id:")) || bytes.HasPrefix(trimmed, []byte("retry:")) {
				continue
			}
			if bytes.HasPrefix(trimmed, []byte("{")) || bytes.HasPrefix(trimmed, []byte("[")) {
				publishStreamError(statusErr{code: http.StatusBadGateway, msg: string(trimmed)}, true)
				break
			}
		}
		errScan := scanner.Err()
		if errScan == nil && !streamFailed && !streamAborted && !terminalDelivered {
			if len(dataLines) > 0 || eventName != "" {
				_ = flushFrame()
			}
		}
		if streamFailed || streamAborted {
			return
		}
		if terminalDelivered {
			return
		}
		if errScan != nil {
			if ctx.Err() != nil {
				return
			}
			helps.RecordAPIResponseError(ctx, e.cfg, errScan)
			if !streamUsage.PublishFailure(ctx, reporter, errScan) {
				reporter.PublishFailure(ctx, errScan)
			}
			select {
			case out <- cliproxyexecutor.StreamChunk{Err: errScan}:
			case <-ctx.Done():
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		if finishEvents, errFinish := prepared.applyPatch.FinishStream(); errFinish != nil || len(finishEvents) > 0 {
			for _, frame := range finishEvents {
				chunks := helps.TranslateStreamWithRegistry(
					ctx, prepared.registry, sdktranslator.FormatOpenAIResponse, prepared.responseFormat,
					req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, frame, &param, claudeInputTokens,
				)
				for i := range chunks {
					if len(chunks[i]) == 0 {
						continue
					}
					select {
					case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i]}:
					case <-ctx.Done():
						return
					}
				}
			}
			if errFinish != nil {
				publishStreamError(statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}, false)
				return
			}
		}
		if !sawAnyFrame && emittedChunks == 0 {
			publishStreamError(statusErr{code: http.StatusBadGateway, msg: "upstream stream closed before first payload"}, false)
			return
		}
		publishStreamError(statusErr{code: http.StatusBadGateway, msg: "upstream stream closed before terminal event", streamTruncated: true}, false)
	}()
	return &cliproxyexecutor.StreamResult{Headers: httpResp.Header.Clone(), Chunks: out}, nil
}

func (e *OpenAICompatExecutor) countResponsesAPITokens(
	ctx context.Context,
	auth *cliproxyauth.Auth,
	req cliproxyexecutor.Request,
	opts cliproxyexecutor.Options,
	compat *config.OpenAICompatibility,
	baseURL string,
	baseModel string,
) (cliproxyexecutor.Response, error) {
	prepared, err := e.prepareResponsesAPIRequest(ctx, auth, req, opts, compat, baseURL, baseModel, false)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	enc, err := helps.TokenizerForModel(baseModel)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	count, err := helps.CountOpenAIResponsesTokens(enc, prepared.translated)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	usageJSON := helps.BuildOpenAIUsageJSON(count)
	translatedUsage := helps.TranslateTokenCountWithRegistry(
		ctx, prepared.registry, sdktranslator.FormatOpenAIResponse, prepared.responseFormat, count, usageJSON,
	)
	return cliproxyexecutor.Response{Payload: translatedUsage}, nil
}

func (e *OpenAICompatExecutor) prepareOpenAICompatResponsesHeaders(httpReq *http.Request, auth *cliproxyauth.Auth, apiKey string, clientHeaders http.Header, stream bool) {
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	ensureOpenAICompatUserAgent(httpReq, clientHeaders)
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(httpReq, attrs, clientHeaders)
	if stream {
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("Cache-Control", "no-cache")
	}
}

func (e *OpenAICompatExecutor) recordOpenAICompatResponsesRequest(ctx context.Context, auth *cliproxyauth.Auth, url string, httpReq *http.Request, body []byte) {
	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID = auth.ID
		authLabel = auth.Label
		authType, authValue = auth.AccountInfo()
	}
	helps.RecordAPIRequest(ctx, e.cfg, helps.UpstreamRequestLog{
		URL:       url,
		Method:    http.MethodPost,
		Headers:   httpReq.Header.Clone(),
		Body:      body,
		Provider:  e.Identifier(),
		AuthID:    authID,
		AuthLabel: authLabel,
		AuthType:  authType,
		AuthValue: authValue,
	})
}

// transformOpenAICompatResponsesTerminal applies request-local apply_patch
// bridging and returns the flat response object plus its terminal event type.
func (e *OpenAICompatExecutor) transformOpenAICompatResponsesTerminal(
	ctx context.Context,
	prepared *openAICompatResponsesPrepared,
	terminal []byte,
) (flat []byte, terminalType string, err error) {
	terminalType = ojson.GetBytesNoCopy(terminal, "type").String()
	if terminalType == "response.completed" || terminalType == "response.incomplete" {
		responseNode := ojson.GetBytesNoCopy(terminal, "response")
		if !responseNode.Exists() {
			return nil, terminalType, statusErr{code: http.StatusBadGateway, msg: "upstream Responses terminal event is missing response"}
		}
		flat = append([]byte(nil), []byte(responseNode.Raw)...)
	} else if terminalType == "response.failed" || terminalType == "error" {
		return nil, terminalType, statusErr{code: http.StatusBadGateway, msg: string(terminal)}
	} else {
		// Flat response object: infer the terminal type from status.
		terminalType = "response.completed"
		if strings.EqualFold(strings.TrimSpace(ojson.GetBytesNoCopy(terminal, "status").String()), "incomplete") {
			terminalType = "response.incomplete"
		}
		flat = append([]byte(nil), terminal...)
	}

	if prepared.applyPatch == nil || !prepared.applyPatch.Active() {
		return flat, terminalType, nil
	}
	bridged, errBridge := prepared.applyPatch.Bridge.TransformNonStream(flat)
	if errBridge != nil {
		return nil, terminalType, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
	}
	if errFinish := prepared.applyPatch.Bridge.Finish(); errFinish != nil {
		return nil, terminalType, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
	}
	return bridged, terminalType, nil
}

// openAICompatResponsesTerminalPayload accepts either a flat Responses object,
// a terminal event envelope, or an SSE body and returns the terminal envelope
// plus whether it is incomplete.
func openAICompatResponsesTerminalPayload(body []byte, contentType string) (envelope []byte, incomplete bool, err error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, false, statusErr{code: http.StatusBadGateway, msg: "upstream returned an empty Responses payload"}
	}
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") ||
		bytes.HasPrefix(trimmed, []byte("data:")) ||
		bytes.HasPrefix(trimmed, []byte("event:")) ||
		bytes.Contains(trimmed, []byte("\ndata:")) {
		envelope, err = openAICompatResponsesTerminalFromSSE(trimmed)
		if err != nil {
			return nil, false, err
		}
		trimmed = envelope
	}
	normalized := openAICompatNormalizeResponsesEvent(trimmed, "")
	eventType := ojson.GetBytesNoCopy(normalized, "type").String()
	if eventType == "response.completed" || eventType == "response.incomplete" {
		return normalized, eventType == "response.incomplete", nil
	}
	if eventType == "response.failed" || eventType == "error" {
		return nil, false, statusErr{code: http.StatusBadGateway, msg: string(normalized)}
	}
	status := strings.ToLower(strings.TrimSpace(ojson.GetBytesNoCopy(normalized, "status").String()))
	if status == "failed" || status == "cancelled" || status == "canceled" {
		return nil, false, statusErr{code: http.StatusBadGateway, msg: string(normalized)}
	}
	if errNode := ojson.GetBytesNoCopy(normalized, "error"); errNode.Exists() && errNode.Type != ojson.Null {
		return nil, false, statusErr{code: http.StatusBadGateway, msg: string(normalized)}
	}
	if status == "incomplete" {
		return normalized, true, nil
	}
	if status == "" && len(ojson.GetBytesNoCopy(normalized, "output").Array()) > 0 && ojson.GetBytesNoCopy(normalized, "type").String() == "" {
		if doc := ojson.NewDoc(normalized); doc != nil {
			if errSet := doc.Set("status", "completed"); errSet == nil {
				normalized = doc.Bytes()
			}
		}
	}
	return normalized, false, nil
}

func openAICompatResponsesTerminalFromSSE(data []byte) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(nil, 52_428_800)
	var eventName string
	var dataLines [][]byte
	var terminal []byte
	var terminalIncomplete bool
	var frameErr error
	flush := func() bool {
		name := eventName
		eventName = ""
		lines := dataLines
		dataLines = nil
		if len(lines) == 0 {
			return false
		}
		payload := bytes.TrimSpace(bytes.Join(lines, []byte("\n")))
		if bytes.Equal(payload, []byte("[DONE]")) || !json.Valid(payload) {
			return false
		}
		normalized := openAICompatNormalizeResponsesEvent(payload, name)
		if streamErr, isError := openAICompatStreamDataError(normalized, name); isError {
			frameErr = streamErr
			return true
		}
		eventType := ojson.GetBytesNoCopy(normalized, "type").String()
		if eventType == "response.completed" || eventType == "response.incomplete" {
			terminal = normalized
			terminalIncomplete = eventType == "response.incomplete"
		}
		return false
	}
	for scanner.Scan() {
		trimmed := bytes.TrimSpace(scanner.Bytes())
		if len(trimmed) == 0 {
			if flush() {
				break
			}
			continue
		}
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			dataLines = append(dataLines, bytes.Clone(bytes.TrimSpace(trimmed[len("data:"):])))
			continue
		}
		if bytes.HasPrefix(trimmed, []byte("event:")) {
			eventName = strings.TrimSpace(string(trimmed[len("event:"):]))
			continue
		}
	}
	if frameErr == nil && len(terminal) == 0 && (len(dataLines) > 0 || eventName != "") {
		_ = flush()
	}
	if frameErr != nil {
		return nil, frameErr
	}
	if len(terminal) == 0 {
		return nil, statusErr{code: http.StatusBadGateway, msg: "upstream SSE body ended before a terminal event"}
	}
	_ = terminalIncomplete
	return terminal, nil
}

func isOpenAICompatResponsesTerminalType(eventType string) bool {
	return eventType == "response.completed" || eventType == "response.incomplete"
}

func openAICompatNormalizeResponsesEvent(payload []byte, eventName string) []byte {
	if len(payload) == 0 || !json.Valid(payload) {
		return payload
	}
	eventType := ojson.GetBytesNoCopy(payload, "type").String()
	newType := ""
	switch {
	case eventType == "" && eventName != "":
		newType = eventName
	case eventType == "response.done":
		status := ojson.GetBytesNoCopy(payload, "response.status").String()
		if status == "" {
			status = ojson.GetBytesNoCopy(payload, "status").String()
		}
		if strings.EqualFold(strings.TrimSpace(status), "incomplete") {
			newType = "response.incomplete"
		} else {
			newType = "response.completed"
		}
	}
	if newType == "" {
		return payload
	}
	doc := ojson.NewDoc(payload)
	if err := doc.Set("type", newType); err != nil {
		return payload
	}
	return doc.Bytes()
}
