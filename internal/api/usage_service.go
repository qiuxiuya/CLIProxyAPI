package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/usagestore"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	log "github.com/sirupsen/logrus"
)

const (
	usageServiceID             = "cpa-manager"
	usageServiceErrorCodeField = "code"
	maxUsageImportBytes        = 64 * 1024 * 1024
	modelPriceSyncSource       = "litellm"
)

var modelPriceSyncURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

type usageServiceInfoResponse struct {
	Service    string `json:"service"`
	Mode       string `json:"mode"`
	StartedAt  int64  `json:"startedAt"`
	Configured bool   `json:"configured"`
}

type usageServiceManagerConfig struct {
	CPAConnection        usageServiceCPAConnection `json:"cpaConnection"`
	Collector            usageServiceCollector     `json:"collector"`
	ExternalUsageService struct {
		Enabled     bool   `json:"enabled"`
		ServiceBase string `json:"serviceBase,omitempty"`
	} `json:"externalUsageService"`
	UpdatedAtMS int64 `json:"updatedAtMs,omitempty"`
}

type usageServiceCPAConnection struct {
	CPABaseURL    string `json:"cpaBaseUrl"`
	ManagementKey string `json:"managementKey,omitempty"`
}

type usageServiceCollector struct {
	Enabled        *bool  `json:"enabled,omitempty"`
	CollectorMode  string `json:"collectorMode,omitempty"`
	Queue          string `json:"queue,omitempty"`
	PopSide        string `json:"popSide,omitempty"`
	BatchSize      int    `json:"batchSize,omitempty"`
	PollIntervalMS int    `json:"pollIntervalMs,omitempty"`
	QueryLimit     int    `json:"queryLimit,omitempty"`
	TLSSkipVerify  bool   `json:"tlsSkipVerify,omitempty"`
}

type usageServiceStatusResponse struct {
	Service     string            `json:"service"`
	DBPath      string            `json:"dbPath"`
	Events      int64             `json:"events"`
	DeadLetters int64             `json:"deadLetters"`
	Collector   usagestore.Status `json:"collector"`
}

// registerUsageServiceRoutes attaches the embedded usage dashboard endpoints.
// They live under the management API and reuse its authentication middleware so
// no separate Usage Service process or management key is required.
func (s *Server) registerUsageServiceRoutes() {
	if s == nil || s.engine == nil || s.mgmt == nil {
		return
	}

	s.engine.GET("/usage-service/info", s.handleUsageServiceInfo)
	s.engine.GET("/usage-service/config", s.usageServiceAuthMiddleware(), s.handleUsageServiceConfig)
	s.engine.PUT("/usage-service/config", s.usageServiceAuthMiddleware(), s.handleUsageServiceConfig)
	s.engine.GET("/usage-service/status", s.usageServiceAuthMiddleware(), s.handleUsageServiceStatus)
	// Compatibility aliases matching the standalone Usage Service contract.
	s.engine.GET("/status", s.usageServiceAuthMiddleware(), s.handleUsageServiceStatus)
	s.engine.POST("/setup", s.handleUsageServiceSetup)

	v0 := s.engine.Group("/v0/management")
	v0.Use(s.usageServiceAuthMiddleware())
	{
		v0.GET("/usage/summary", s.handleUsageSummary)
		v0.GET("/usage/accounts", s.handleUsageBreakdownPage(usagestore.UsageBreakdownAccounts))
		v0.GET("/usage/api-keys", s.handleUsageBreakdownPage(usagestore.UsageBreakdownAPIKeys))
		v0.GET("/usage/realtime", s.handleUsageBreakdownPage(usagestore.UsageBreakdownRealtime))
		v0.GET("/usage/models", s.handleUsageBreakdownPage(usagestore.UsageBreakdownModels))
		v0.GET("/usage/export", s.handleUsageExport)
		v0.POST("/usage/import", s.handleUsageImport)

		v0.GET("/model-prices", s.handleGetModelPrices)
		v0.PUT("/model-prices", s.handlePutModelPrices)
		v0.POST("/model-prices/sync", s.handleSyncModelPrices)

		v0.GET("/api-key-aliases", s.handleGetAPIKeyAliases)
		v0.PUT("/api-key-aliases", s.handlePutAPIKeyAliases)
		v0.DELETE("/api-key-aliases/:hash", s.handleDeleteAPIKeyAlias)
	}
}

// usageServiceAuthMiddleware authenticates requests with the same management key
// accepted by the regular management API.
func (s *Server) usageServiceAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s == nil || s.mgmt == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "management unavailable"})
			return
		}
		if !s.usageServiceAvailable(c) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// The management middleware authenticates and advances the chain itself.
		s.mgmt.Middleware()(c)
	}
}

func (s *Server) usageServiceAvailable(c *gin.Context) bool {
	cfg := s.getConfig()
	if cfg == nil || cfg.Home.Enabled || cfg.RemoteManagement.DisableControlPanel {
		c.AbortWithStatus(http.StatusNotFound)
		return false
	}
	return true
}

func (s *Server) usageRecorder() *usagestore.Recorder {
	if s == nil {
		return nil
	}
	return s.usage
}

// usageStore returns the embedded store or writes an error response when the
// platform does not support the pure-Go SQLite driver.
func (s *Server) usageStore(c *gin.Context) *usagestore.Store {
	recorder := s.usageRecorder()
	if recorder == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage store unavailable", "code": "usage_service_not_configured"})
		return nil
	}
	store := recorder.Store()
	if store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage store unavailable", "code": "usage_service_not_configured"})
		return nil
	}
	return store
}

func (s *Server) handleUsageServiceInfo(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	configured := false
	if s != nil && s.usage != nil {
		configured = s.usage.Enabled()
	}
	c.JSON(http.StatusOK, usageServiceInfoResponse{
		Service:    usageServiceID,
		Mode:       "embedded",
		StartedAt:  s.startedAt,
		Configured: configured,
	})
}

func (s *Server) handleUsageServiceConfig(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	if c.Request.Method == http.MethodGet {
		s.writeUsageServiceConfig(c)
		return
	}
	var req struct {
		Config usageServiceManagerConfig `json:"config"`
	}
	if errBind := c.ShouldBindJSON(&req); errBind != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errBind)
		return
	}
	enabled := true
	if req.Config.Collector.Enabled != nil {
		enabled = *req.Config.Collector.Enabled
	}
	if s.usage != nil {
		s.usage.SetEnabled(enabled)
	}
	s.writeUsageServiceConfig(c)
}

func (s *Server) writeUsageServiceConfig(c *gin.Context) {
	cfg := s.getConfig()
	enabled := true
	if s.usage != nil {
		enabled = s.usage.Enabled()
	}
	response := usageServiceManagerConfig{
		CPAConnection: usageServiceCPAConnection{
			CPABaseURL:    fmt.Sprintf("http://127.0.0.1:%d", cfgPort(cfg)),
			ManagementKey: "embedded-managed",
		},
		Collector: usageServiceCollector{
			Enabled:        boolPointer(enabled),
			CollectorMode:  "embedded",
			Queue:          "usage",
			PopSide:        "right",
			BatchSize:      100,
			PollIntervalMS: 500,
			QueryLimit:     50000,
		},
	}
	retention := 60
	usageStatsEnabled := false
	if cfg != nil {
		retention = cfg.RedisUsageQueueRetentionSeconds
		if retention <= 0 {
			retention = 60
		}
		usageStatsEnabled = cfg.UsageStatisticsEnabled
	}
	c.JSON(http.StatusOK, map[string]any{
		"config": response,
		"source": "embedded",
		"cpaUsage": map[string]any{
			"usageStatisticsEnabled":          usageStatsEnabled,
			"redisUsageQueueRetentionSeconds": retention,
			"retentionSourceDefault":          false,
		},
	})
}

// handleUsageServiceSetup accepts the standalone setup payload and maps it to
// the embedded toggle. The CPA connection is implicit, so only monitoring
// enablement is honored.
func (s *Server) handleUsageServiceSetup(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	var req struct {
		RequestMonitoringEnabled *bool `json:"requestMonitoringEnabled"`
	}
	if errBind := c.ShouldBindJSON(&req); errBind != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errBind)
		return
	}
	enabled := true
	if req.RequestMonitoringEnabled != nil {
		enabled = *req.RequestMonitoringEnabled
	}
	if s.usage != nil {
		s.usage.SetEnabled(enabled)
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func cfgPort(cfg *config.Config) int {
	if cfg == nil || cfg.Port == 0 {
		return 8317
	}
	return cfg.Port
}

func boolPointer(value bool) *bool {
	return &value
}

func (s *Server) handleUsageServiceStatus(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	var events, deadLetters int64
	if store := s.usageStore(c); store != nil {
		countedEvents, countedDead, errCount := store.Counts(c.Request.Context())
		if errCount != nil {
			writeUsageServiceError(c, http.StatusInternalServerError, errCount)
			return
		}
		events, deadLetters = countedEvents, countedDead
	} else {
		return
	}
	status := usagestore.Status{}
	if s.usage != nil {
		status = s.usage.Status()
	}
	status.DeadLetters = deadLetters
	c.JSON(http.StatusOK, usageServiceStatusResponse{
		Service:     usageServiceID,
		DBPath:      s.usageDBPath,
		Events:      events,
		DeadLetters: deadLetters,
		Collector:   status,
	})
}

func (s *Server) handleUsageSummary(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	filter, errFilter := parseUsageSummaryFilter(c)
	if errFilter != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errFilter)
		return
	}
	summary, errSummary := store.UsageSummary(c.Request.Context(), filter)
	if errSummary != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errSummary)
		return
	}
	c.JSON(http.StatusOK, summary)
}

func (s *Server) handleUsageBreakdownPage(kind usagestore.UsageBreakdownKind) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.usageServiceAvailable(c) {
			return
		}
		store := s.usageStore(c)
		if store == nil {
			return
		}
		filter, errFilter := parseUsageSummaryFilter(c)
		if errFilter != nil {
			writeUsageServiceError(c, http.StatusBadRequest, errFilter)
			return
		}
		pageFilter, errPageFilter := parseUsagePageFilter(c)
		if errPageFilter != nil {
			writeUsageServiceError(c, http.StatusBadRequest, errPageFilter)
			return
		}
		page, errPage := store.UsageBreakdownPage(c.Request.Context(), kind, filter, pageFilter)
		if errPage != nil {
			writeUsageServiceError(c, http.StatusInternalServerError, errPage)
			return
		}
		c.JSON(http.StatusOK, page)
	}
}

func parseUsageSummaryFilter(c *gin.Context) (usagestore.UsageSummaryFilter, error) {
	var filter usagestore.UsageSummaryFilter
	query := c.Request.URL.Query()
	if raw := strings.TrimSpace(query.Get("start_ms")); raw != "" {
		value, errParse := strconv.ParseInt(raw, 10, 64)
		if errParse != nil {
			return filter, fmt.Errorf("invalid start_ms")
		}
		filter.StartMS = &value
	}
	if raw := strings.TrimSpace(query.Get("end_ms")); raw != "" {
		value, errParse := strconv.ParseInt(raw, 10, 64)
		if errParse != nil {
			return filter, fmt.Errorf("invalid end_ms")
		}
		filter.EndMS = &value
	}
	if filter.StartMS != nil && filter.EndMS != nil && *filter.StartMS > *filter.EndMS {
		return filter, fmt.Errorf("start_ms must be less than or equal to end_ms")
	}
	filter.Account = strings.TrimSpace(query.Get("account"))
	filter.Provider = strings.TrimSpace(query.Get("provider"))
	filter.Model = strings.TrimSpace(query.Get("model"))
	filter.Channel = strings.TrimSpace(query.Get("channel"))
	filter.APIKeyHash = strings.TrimSpace(query.Get("api_key_hash"))
	filter.Search = strings.TrimSpace(query.Get("search"))
	filter.SearchAPIKeyHash = strings.TrimSpace(query.Get("search_api_key_hash"))
	filter.Status = strings.TrimSpace(query.Get("status"))
	if filter.Status != "" && filter.Status != "success" && filter.Status != "failed" {
		return filter, fmt.Errorf("invalid status")
	}
	return filter, nil
}

func parseUsagePageFilter(c *gin.Context) (usagestore.UsagePageFilter, error) {
	var filter usagestore.UsagePageFilter
	query := c.Request.URL.Query()
	if raw := strings.TrimSpace(query.Get("page")); raw != "" {
		value, errParse := strconv.Atoi(raw)
		if errParse != nil || value <= 0 {
			return filter, fmt.Errorf("invalid page")
		}
		filter.Page = value
	}
	if raw := strings.TrimSpace(query.Get("page_size")); raw != "" {
		value, errParse := strconv.Atoi(raw)
		if errParse != nil || value <= 0 {
			return filter, fmt.Errorf("invalid page_size")
		}
		if value > usagestore.MaxUsagePageSize {
			return filter, fmt.Errorf("page_size must be less than or equal to %d", usagestore.MaxUsagePageSize)
		}
		filter.PageSize = value
	}
	filter.SortKey = strings.TrimSpace(query.Get("sort_key"))
	if filter.SortKey != "" && !usagestore.IsUsageSortKey(filter.SortKey) {
		return filter, fmt.Errorf("invalid sort_key")
	}
	filter.SortDirection = strings.TrimSpace(query.Get("sort_direction"))
	if filter.SortDirection != "" && filter.SortDirection != "asc" && filter.SortDirection != "desc" {
		return filter, fmt.Errorf("invalid sort_direction")
	}
	return filter, nil
}

func (s *Server) handleUsageExport(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	data, errExport := store.ExportJSONL(c.Request.Context())
	if errExport != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errExport)
		return
	}
	c.Header("Content-Type", "application/x-ndjson")
	c.Header("Content-Disposition", `attachment; filename="usage-events.jsonl"`)
	_, _ = c.Writer.Write(data)
}

func (s *Server) handleUsageImport(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxUsageImportBytes)
	data, errRead := io.ReadAll(body)
	if errRead != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(errRead, &maxBytesErr) {
			writeUsageServiceError(c, http.StatusRequestEntityTooLarge, errRead)
			return
		}
		writeUsageServiceError(c, http.StatusBadRequest, errRead)
		return
	}
	parsed, errParse := usagestore.ParseImportPayload(data)
	if errParse != nil {
		c.JSON(http.StatusBadRequest, map[string]any{
			"error":       errParse.Error(),
			"code":        "import_invalid",
			"format":      parsed.Format,
			"failed":      parsed.Failed,
			"unsupported": parsed.Unsupported,
			"warnings":    parsed.Warnings,
		})
		return
	}
	result, errInsert := store.InsertEvents(c.Request.Context(), parsed.Events)
	if errInsert != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errInsert)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"format":      parsed.Format,
		"added":       result.Inserted,
		"skipped":     result.Skipped,
		"total":       len(parsed.Events),
		"failed":      parsed.Failed,
		"unsupported": parsed.Unsupported,
		"warnings":    parsed.Warnings,
	})
}

func (s *Server) handleGetModelPrices(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	prices, errPrices := store.LoadModelPrices(c.Request.Context())
	if errPrices != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errPrices)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"prices": prices})
}

func (s *Server) handlePutModelPrices(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	var req struct {
		Prices map[string]usagestore.ModelPrice `json:"prices"`
	}
	if errBind := c.ShouldBindJSON(&req); errBind != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errBind)
		return
	}
	if req.Prices == nil {
		writeUsageServiceError(c, http.StatusBadRequest, errors.New("prices are required"))
		return
	}
	if errSave := store.SaveModelPrices(c.Request.Context(), req.Prices); errSave != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errSave)
		return
	}
	prices, errPrices := store.LoadModelPrices(c.Request.Context())
	if errPrices != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errPrices)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"prices": prices})
}

func (s *Server) handleSyncModelPrices(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	var req struct {
		Models []string `json:"models"`
	}
	if errBind := c.ShouldBindJSON(&req); errBind != nil && !errors.Is(errBind, io.EOF) {
		writeUsageServiceError(c, http.StatusBadRequest, errBind)
		return
	}
	remotePrices, skipped, errFetch := fetchLiteLLMModelPrices(c.Request.Context(), s.getConfig())
	if errFetch != nil {
		writeUsageServiceError(c, http.StatusBadGateway, errFetch)
		return
	}
	selectedPrices, unmatched := selectModelPrices(remotePrices, req.Models)
	result, errUpsert := store.UpsertSyncedModelPrices(c.Request.Context(), selectedPrices)
	if errUpsert != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errUpsert)
		return
	}
	prices, errPrices := store.LoadModelPrices(c.Request.Context())
	if errPrices != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errPrices)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"source":    modelPriceSyncSource,
		"imported":  result.Imported,
		"skipped":   result.Skipped + skipped,
		"unmatched": unmatched,
		"prices":    prices,
	})
}

func (s *Server) handleGetAPIKeyAliases(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	aliases, errAliases := store.LoadAPIKeyAliases(c.Request.Context())
	if errAliases != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errAliases)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"items": aliases})
}

func (s *Server) handlePutAPIKeyAliases(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	var req struct {
		Items              []usagestore.APIKeyAlias `json:"items"`
		ActiveAPIKeyHashes []string                 `json:"activeApiKeyHashes,omitempty"`
	}
	if errBind := c.ShouldBindJSON(&req); errBind != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errBind)
		return
	}
	if req.Items == nil {
		writeUsageServiceError(c, http.StatusBadRequest, errors.New("api key aliases are required"))
		return
	}
	if errUpsert := store.UpsertAPIKeyAliases(c.Request.Context(), req.Items, req.ActiveAPIKeyHashes); errUpsert != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errUpsert)
		return
	}
	aliases, errAliases := store.LoadAPIKeyAliases(c.Request.Context())
	if errAliases != nil {
		writeUsageServiceError(c, http.StatusInternalServerError, errAliases)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"items": aliases})
}

func (s *Server) handleDeleteAPIKeyAlias(c *gin.Context) {
	if !s.usageServiceAvailable(c) {
		return
	}
	store := s.usageStore(c)
	if store == nil {
		return
	}
	if errDelete := store.DeleteAPIKeyAlias(c.Request.Context(), c.Param("hash")); errDelete != nil {
		writeUsageServiceError(c, http.StatusBadRequest, errDelete)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func fetchLiteLLMModelPrices(ctx context.Context, cfg *config.Config) (map[string]usagestore.ModelPrice, int, error) {
	client := newUsageHTTPClient(cfg)
	req, errRequest := http.NewRequestWithContext(ctx, http.MethodGet, modelPriceSyncURL, nil)
	if errRequest != nil {
		return nil, 0, errRequest
	}
	res, errDo := client.Do(req)
	if errDo != nil {
		return nil, 0, errDo
	}
	defer func() {
		if errClose := res.Body.Close(); errClose != nil {
			log.WithError(errClose).Debug("failed to close model price response body")
		}
	}()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, 0, errors.New("model price sync failed: " + res.Status)
	}
	var payload map[string]json.RawMessage
	if errDecode := json.NewDecoder(res.Body).Decode(&payload); errDecode != nil {
		return nil, 0, errDecode
	}
	prices := map[string]usagestore.ModelPrice{}
	skipped := 0
	for model, raw := range payload {
		if model == "" || model == "sample_spec" {
			skipped++
			continue
		}
		var entry map[string]any
		if errUnmarshal := json.Unmarshal(raw, &entry); errUnmarshal != nil {
			skipped++
			continue
		}
		prompt, hasPrompt := readFloat(entry, "input_cost_per_token")
		completion, hasCompletion := readFloat(entry, "output_cost_per_token")
		cache, hasCache := readFloat(entry, "cache_read_input_token_cost")
		if !hasCache {
			cache, hasCache = readFloat(entry, "cache_read_cost_per_token")
		}
		if !hasPrompt && !hasCompletion {
			skipped++
			continue
		}
		if !hasPrompt {
			prompt = 0
		}
		if !hasCompletion {
			completion = 0
		}
		if !hasCache {
			cache = prompt
		}
		prices[model] = usagestore.ModelPrice{
			Prompt:        prompt * 1_000_000,
			Completion:    completion * 1_000_000,
			Cache:         cache * 1_000_000,
			Source:        modelPriceSyncSource,
			SourceModelID: model,
			RawJSON:       string(raw),
		}
	}
	return prices, skipped, nil
}

func newUsageHTTPClient(cfg *config.Config) *http.Client {
	client := &http.Client{Timeout: 30 * time.Second}
	if cfg == nil || strings.TrimSpace(cfg.ProxyURL) == "" {
		return client
	}
	util.SetProxy(&cfg.SDKConfig, client)
	return client
}

func selectModelPrices(prices map[string]usagestore.ModelPrice, models []string) (map[string]usagestore.ModelPrice, []string) {
	wanted := make([]string, 0, len(models))
	seen := map[string]struct{}{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		wanted = append(wanted, model)
	}
	if len(wanted) == 0 {
		copied := make(map[string]usagestore.ModelPrice, len(prices))
		for key, value := range prices {
			copied[key] = value
		}
		return copied, nil
	}
	selected := map[string]usagestore.ModelPrice{}
	unmatched := []string{}
	for _, model := range wanted {
		if price, ok := prices[model]; ok {
			selected[model] = price
			continue
		}
		lower := strings.ToLower(model)
		matched := false
		for key, price := range prices {
			if strings.ToLower(key) == lower {
				selected[model] = price
				matched = true
				break
			}
		}
		if !matched {
			unmatched = append(unmatched, model)
		}
	}
	return selected, unmatched
}

func readFloat(entry map[string]any, key string) (float64, bool) {
	value, ok := entry[key]
	if !ok || value == nil {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		parsed, errParse := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return parsed, errParse == nil
	default:
		return 0, false
	}
}

func writeUsageServiceError(c *gin.Context, status int, err error) {
	c.JSON(status, gin.H{
		"error": err.Error(),
		"code":  usageServiceErrorCode(err),
	})
}

func usageServiceErrorCode(err error) string {
	message := err.Error()
	switch {
	case strings.Contains(message, "prices are required"):
		return "prices_required"
	case strings.Contains(message, "api key aliases are required"):
		return "api_key_aliases_required"
	case strings.Contains(message, "api key alias already exists"):
		return "api_key_alias_duplicate"
	case strings.Contains(message, "model price sync failed"):
		return "model_price_sync_failed"
	case strings.Contains(message, "invalid management key"):
		return "invalid_management_key"
	case strings.Contains(message, "usage_service_not_configured"):
		return "usage_service_not_configured"
	default:
		return "request_failed"
	}
}
