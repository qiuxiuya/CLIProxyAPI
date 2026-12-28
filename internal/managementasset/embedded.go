package managementasset

import (
	"embed"
	"net/http"
	"os"
	"strings"
)

//go:embed assets/management.html
var embeddedPanel embed.FS

const embeddedPanelPath = "assets/management.html"

// EmbeddedPanel returns the bundled management control panel bytes.
func EmbeddedPanel() ([]byte, error) {
	return embeddedPanel.ReadFile(embeddedPanelPath)
}

// HasEmbeddedPanel reports whether a bundled control panel is available.
func HasEmbeddedPanel() bool {
	data, errRead := embeddedPanel.ReadFile(embeddedPanelPath)
	return errRead == nil && len(data) > 0
}

// ServeEmbeddedPanel writes the bundled control panel to w.
func ServeEmbeddedPanel(w http.ResponseWriter) bool {
	data, errRead := EmbeddedPanel()
	if errRead != nil || len(data) == 0 {
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
	return true
}

// ExternalPanelOverride returns the configured MANAGEMENT_STATIC_PATH file when
// present on disk. It lets operators replace the bundled panel.
func ExternalPanelOverride(configFilePath string) (string, bool) {
	if strings.TrimSpace(os.Getenv("MANAGEMENT_STATIC_PATH")) == "" {
		return "", false
	}
	filePath := FilePath(configFilePath)
	if strings.TrimSpace(filePath) == "" {
		return "", false
	}
	if info, errStat := os.Stat(filePath); errStat != nil || info.IsDir() {
		return "", false
	}
	return filePath, true
}
