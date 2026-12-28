package api

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/usagestore"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

const (
	usageDBFileName     = "usage.sqlite"
	defaultUsageDataDir = "data"
)

// resolveUsageDBPath resolves where the embedded usage SQLite database lives.
// It follows the same "data" layout as the local KV store: an explicit
// kv-store.path keeps usage.sqlite in the same directory, and otherwise the
// database lives under "<config dir>/data/usage.sqlite" (falling back to
// "./data/usage.sqlite" when no config file is known).
// Priority: USAGE_DB_PATH > USAGE_DATA_DIR > kv-store.path dir > <config dir>/data.
func resolveUsageDBPath(configFilePath string, cfg *config.Config) string {
	if explicit := strings.TrimSpace(os.Getenv("USAGE_DB_PATH")); explicit != "" {
		return cleanUsagePath(explicit)
	}
	if dataDir := strings.TrimSpace(os.Getenv("USAGE_DATA_DIR")); dataDir != "" {
		return filepath.Join(cleanUsagePath(dataDir), usageDBFileName)
	}
	if cfg != nil {
		if kvPath := strings.TrimSpace(cfg.KVStore.Path); kvPath != "" {
			return filepath.Join(cleanUsagePath(filepath.Dir(kvPath)), usageDBFileName)
		}
	}
	baseDir := strings.TrimSpace(configFilePath)
	if baseDir != "" {
		if info, errStat := os.Stat(baseDir); errStat == nil && info.IsDir() {
			baseDir = baseDir
		} else {
			baseDir = filepath.Dir(baseDir)
		}
	}
	if baseDir == "" {
		baseDir = "."
	}
	return filepath.Join(cleanUsagePath(baseDir), defaultUsageDataDir, usageDBFileName)
}

func cleanUsagePath(path string) string {
	expanded := strings.TrimSpace(path)
	if strings.HasPrefix(expanded, "~") {
		if home, errHome := os.UserHomeDir(); errHome == nil {
			expanded = filepath.Join(home, strings.TrimLeft(expanded, "~/"))
		}
	}
	if !filepath.IsAbs(expanded) {
		if abs, errAbs := filepath.Abs(expanded); errAbs == nil {
			expanded = abs
		}
	}
	return filepath.Clean(expanded)
}

// authSnapshotResolver returns a resolver that maps auth indices to credential
// metadata using the live auth manager. It caches results briefly to avoid
// repeated cloning on bursty traffic.
func (s *Server) authSnapshotResolver(manager *coreauth.Manager) usagestore.SnapshotResolver {
	if manager == nil {
		return nil
	}
	var (
		lastRefresh time.Time
		snapshots   map[string]usagestore.AuthSnapshot
	)
	const cacheTTL = 15 * time.Second
	return func(authIndex string) (usagestore.AuthSnapshot, bool) {
		authIndex = strings.TrimSpace(authIndex)
		if authIndex == "" {
			return usagestore.AuthSnapshot{}, false
		}
		now := time.Now()
		if snapshots == nil || now.Sub(lastRefresh) > cacheTTL {
			snapshots = buildAuthSnapshots(manager)
			lastRefresh = now
		}
		snapshot, ok := snapshots[authIndex]
		return snapshot, ok
	}
}

func buildAuthSnapshots(manager *coreauth.Manager) map[string]usagestore.AuthSnapshot {
	auths := manager.List()
	capturedAt := time.Now().UnixMilli()
	out := make(map[string]usagestore.AuthSnapshot, len(auths))
	for _, auth := range auths {
		if auth == nil {
			continue
		}
		index := strings.TrimSpace(auth.EnsureIndex())
		if index == "" {
			continue
		}
		accountType, accountValue := auth.AccountInfo()
		account := ""
		if !strings.EqualFold(accountType, "api_key") {
			account = accountValue
		}
		label := strings.TrimSpace(auth.Label)
		if label == "" {
			label = strings.TrimSpace(auth.FileName)
		}
		if account == "" {
			account = firstNonEmptyUsage(label, strings.TrimSpace(auth.FileName), accountValue)
		}
		out[index] = usagestore.AuthSnapshot{
			Account:      account,
			Label:        label,
			FileName:     strings.TrimSpace(auth.FileName),
			Provider:     strings.TrimSpace(auth.Provider),
			ProjectID:    authProjectIDValue(auth),
			CapturedAtMS: capturedAt,
		}
	}
	return out
}

func authProjectIDValue(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if auth.Metadata != nil {
		if v, ok := auth.Metadata["project_id"].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if auth.Attributes != nil {
		if v := strings.TrimSpace(auth.Attributes["project_id"]); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmptyUsage(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
