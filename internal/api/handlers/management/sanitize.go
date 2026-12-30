package management

import (
	"net/http"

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
