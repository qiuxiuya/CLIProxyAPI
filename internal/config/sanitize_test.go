package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSanitizeConfigRoundTrip(t *testing.T) {
	raw := []byte("config-version: 8\nsanitize:\n  enabled: true\n  secrets: true\n  personal: true\n  words:\n    - Acme\n  words-any-case: true\n  actions:\n    API_KEY: block\n  max-bytes: 4096\n")
	cfg, err := ParseConfigBytes(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	s := cfg.Sanitize
	if !s.Enabled || !s.Secrets || !s.Personal || !s.WordsAnyCase || s.EffectiveMaxBytes() != 4096 {
		t.Fatalf("unexpected sanitize config: %+v", s)
	}
	if len(s.Words) != 1 || s.Words[0] != "Acme" || s.Actions["API_KEY"] != "block" {
		t.Fatalf("unexpected sanitize values: %+v", s)
	}
	if errValidate := ValidateV8Config(raw); errValidate != nil {
		t.Fatalf("validate v8: %v", errValidate)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(path, raw, 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}
	if errSave := SaveConfigPreserveComments(path, cfg, true); errSave != nil {
		t.Fatalf("save: %v", errSave)
	}
	reloaded, errReload := LoadConfig(path)
	if errReload != nil {
		t.Fatalf("reload: %v", errReload)
	}
	if !reloaded.Sanitize.Enabled || !reloaded.Sanitize.Personal || reloaded.Sanitize.Actions["API_KEY"] != "block" {
		t.Fatalf("reloaded sanitize lost values: %+v", reloaded.Sanitize)
	}
}
