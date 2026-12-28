package api

import (
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestResolveUsageDBPathDefaultsToDataDir(t *testing.T) {
	t.Setenv("USAGE_DB_PATH", "")
	t.Setenv("USAGE_DATA_DIR", "")

	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "config.yaml")
	got := resolveUsageDBPath(configPath, &config.Config{})
	want := filepath.Join(configDir, "data", "usage.sqlite")
	if got != want {
		t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
	}
}

func TestResolveUsageDBPathUsesKVStoreDirectory(t *testing.T) {
	t.Setenv("USAGE_DB_PATH", "")
	t.Setenv("USAGE_DATA_DIR", "")

	kvPath := filepath.Join(t.TempDir(), "kv.db")
	got := resolveUsageDBPath(filepath.Join(t.TempDir(), "config.yaml"), &config.Config{KVStore: config.KVStoreConfig{Path: kvPath}})
	want := filepath.Join(filepath.Dir(kvPath), "usage.sqlite")
	if got != want {
		t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
	}
}

func TestResolveUsageDBPathEnvOverrides(t *testing.T) {
	t.Run("USAGE_DATA_DIR", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("USAGE_DB_PATH", "")
		t.Setenv("USAGE_DATA_DIR", dataDir)

		got := resolveUsageDBPath(filepath.Join(t.TempDir(), "config.yaml"), &config.Config{KVStore: config.KVStoreConfig{Path: filepath.Join(t.TempDir(), "kv.db")}})
		want := filepath.Join(cleanUsagePath(dataDir), "usage.sqlite")
		if got != want {
			t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
		}
	})

	t.Run("USAGE_DB_PATH", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "custom.sqlite")
		t.Setenv("USAGE_DB_PATH", dbPath)
		t.Setenv("USAGE_DATA_DIR", t.TempDir())

		got := resolveUsageDBPath(filepath.Join(t.TempDir(), "config.yaml"), &config.Config{KVStore: config.KVStoreConfig{Path: filepath.Join(t.TempDir(), "kv.db")}})
		want := cleanUsagePath(dbPath)
		if got != want {
			t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
		}
	})
}
