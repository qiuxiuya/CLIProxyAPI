package management

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/sanitize"
)

// GetSanitize returns the outbound request masking configuration.
func (h *Handler) GetSanitize(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusOK, sanitize.Config{})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		c.JSON(http.StatusOK, sanitize.Config{})
		return
	}
	c.JSON(http.StatusOK, h.cfg.Sanitize)
}

// GetSanitizeModel reports the local detector's install/load state.
func (h *Handler) GetSanitizeModel(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusOK, sanitize.Status(""))
		return
	}
	h.mu.Lock()
	modelDir := ""
	if h.cfg != nil {
		modelDir = h.cfg.Sanitize.ModelDir
	}
	h.mu.Unlock()
	c.JSON(http.StatusOK, sanitize.Status(modelDir))
}

// PostSanitizeModelFetch starts a background model download.
func (h *Handler) PostSanitizeModelFetch(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	h.mu.Lock()
	modelDir := ""
	if h.cfg != nil {
		modelDir = h.cfg.Sanitize.ModelDir
	}
	h.mu.Unlock()
	sanitize.FetchModelAsync(modelDir)
	c.JSON(http.StatusOK, sanitize.Status(modelDir))
}

// PutSanitize replaces the outbound request masking configuration and persists it.
func (h *Handler) PutSanitize(c *gin.Context) {
	if h == nil || h.cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	var value sanitize.Config
	if err := c.ShouldBindJSON(&value); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	if value.MaxBytes < 0 || value.MaxBytes > 64<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sanitize_config"})
		return
	}
	if len(value.Rules) > 0 {
		if _, err := redact.CheckRules(value.Rules); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sanitize_rules", "message": err.Error()})
			return
		}
	}
	value.Normalize()
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	h.cfg.Sanitize = value
	snapshot, ok := h.saveConfigAndSnapshotLocked(c)
	h.mu.Unlock()
	if !ok {
		return
	}
	h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
	c.JSON(http.StatusOK, value)
}

// GetSanitizeRecords returns a page of masking records, newest first.
func (h *Handler) GetSanitizeRecords(c *gin.Context) {
	q := c.QueryArray("kind")
	kind := c.Query("kind")
	if len(q) > 0 {
		kind = strings.Join(q, ",")
	}
	before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
	limit, _ := strconv.Atoi(c.Query("limit"))
	filter := sanitize.Filter{
		Kind:    kind,
		By:      c.Query("by"),
		Blocked: c.Query("blocked") == "1",
	}
	search := strings.TrimSpace(c.Query("q"))
	if search != "" {
		qLower := strings.ToLower(search)
		filter.Value = func(v sanitize.Value) bool {
			if v.Placeholder == search {
				return true
			}
			val, ok := redact.Value(v.Placeholder)
			if !ok {
				return false
			}
			return strings.Contains(strings.ToLower(val), qLower)
		}
	}
	recs, more := sanitize.List(before, limit, filter)
	if recs == nil {
		recs = []sanitize.Record{}
	}
	c.JSON(http.StatusOK, gin.H{"records": recs, "more": more})
}

// GetSanitizeSummary returns counts over the last days days.
func (h *Handler) GetSanitizeSummary(c *gin.Context) {
	days, _ := strconv.Atoi(c.Query("days"))
	c.JSON(http.StatusOK, sanitize.Summary(days))
}

// GetSanitizeRecord returns one masking record.
func (h *Handler) GetSanitizeRecord(c *gin.Context) {
	key, _ := strconv.ParseInt(c.Query("key"), 10, 64)
	rec, ok := sanitize.Get(key)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	c.JSON(http.StatusOK, rec)
}

// GetSanitizeValue reveals the value behind a placeholder while it is
// still held in memory.
func (h *Handler) GetSanitizeValue(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	v, ok := redact.Value(c.Query("p"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"value": v})
}

// PostSanitizePreview masks text without recording anything.
func (h *Handler) PostSanitizePreview(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	h.mu.Lock()
	sc := sanitize.Config{}
	if h.cfg != nil {
		sc = h.cfg.Sanitize
	}
	h.mu.Unlock()
	var in struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	if len(in.Text) > 64<<10 {
		in.Text = in.Text[:64<<10]
	}
	opts := sc.Options()
	places := redact.Places(in.Text, opts)
	var b strings.Builder
	last := 0
	type hit struct {
		Kind        string `json:"kind"`
		By          string `json:"by"`
		Action      string `json:"action,omitempty"`
		Placeholder string `json:"placeholder"`
		Head        string `json:"head,omitempty"`
		Len         int    `json:"len"`
	}
	hits := make([]hit, 0, len(places))
	for _, p := range places {
		if p.Start < last || p.End > len(in.Text) {
			continue
		}
		b.WriteString(in.Text[last:p.Start])
		b.WriteString(p.Hit.Placeholder)
		last = p.End
		hits = append(hits, hit{
			Kind: p.Hit.Kind, By: p.Hit.By, Action: p.Hit.Action,
			Placeholder: p.Hit.Placeholder, Head: p.Hit.Head, Len: p.Hit.Len,
		})
	}
	b.WriteString(in.Text[last:])
	c.JSON(http.StatusOK, gin.H{"text": b.String(), "hits": hits, "off": !sc.Wanted()})
}

// PostSanitizeClear deletes every kept masking record.
func (h *Handler) PostSanitizeClear(c *gin.Context) {
	if err := sanitize.Clear(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cleared": true})
}
