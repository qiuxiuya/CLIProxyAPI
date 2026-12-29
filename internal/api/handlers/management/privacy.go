package management

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/privacy"
)

func (h *Handler) GetPrivacy(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusOK, privacy.Config{})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		c.JSON(http.StatusOK, privacy.Config{})
		return
	}
	c.JSON(http.StatusOK, h.cfg.Privacy)
}

func (h *Handler) PutPrivacy(c *gin.Context) {
	if h == nil || h.cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	var value privacy.Config
	if err := c.ShouldBindJSON(&value); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	if value.MaxBytes < 0 || value.MaxBytes > 64<<20 || value.Concurrency < 0 || value.Concurrency > 64 || value.TimeoutMS < 0 || value.TimeoutMS > 60000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_privacy_config"})
		return
	}
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config_unavailable"})
		return
	}
	h.cfg.Privacy = value
	if err := os.MkdirAll(filepath.Dir(h.configFilePath), 0o755); err != nil {
		h.mu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed", "message": err.Error()})
		return
	}
	if _, err := os.Stat(h.configFilePath); os.IsNotExist(err) {
		if err = os.WriteFile(h.configFilePath, []byte("{}"), 0o600); err != nil {
			h.mu.Unlock()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed", "message": err.Error()})
			return
		}
	}
	snapshot, ok := h.saveConfigAndSnapshotLocked(c)
	h.mu.Unlock()
	if !ok {
		return
	}
	h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
	c.JSON(http.StatusOK, value)
}
