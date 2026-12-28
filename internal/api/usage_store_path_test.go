package api

import (
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestResolveUsageDBPathShareKVDirectory(t *testing.T) {
	kvPath := filepath.Join(t.TempDir(), "kv.db")
	got := resolveUsageDBPath(&config.Config{KVStore: config.KVStoreConfig{Path: kvPath}})
	want := filepath.Join(filepath.Dir(kvPath), "usage.sqlite")
	if got != want {
		t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
	}
}

func TestResolveUsageDBPathDefaultsToAuthDir(t *testing.T) {
	authDir := t.TempDir()
	got := resolveUsageDBPath(&config.Config{AuthDir: authDir})
	want := filepath.Join(authDir, "usage.sqlite")
	if got != want {
		t.Fatalf("resolveUsageDBPath() = %q, want %q", got, want)
	}
}
