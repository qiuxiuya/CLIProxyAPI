package config

import (
	"strings"
	"testing"
)

func TestParseOpenAICompatBalanceFields(t *testing.T) {
	raw := []byte(`openai-compatibility:
  - name: relay
    base-url: https://relay.example/v1
    balance-url: https://relay.example/api/usage/token
    balance-path: "$data.total_available / 500000"
    balance-method: post
    balance-token: acct-token
    api-key-entries:
      - api-key: sk-1
`)
	cfg, errParse := ParseConfigBytes(raw)
	if errParse != nil {
		t.Fatalf("ParseConfigBytes() error = %v", errParse)
	}
	if len(cfg.OpenAICompatibility) != 1 {
		t.Fatalf("openai-compatibility len = %d, want 1", len(cfg.OpenAICompatibility))
	}
	entry := cfg.OpenAICompatibility[0]
	if entry.BalanceURL != "https://relay.example/api/usage/token" {
		t.Errorf("balance-url = %q", entry.BalanceURL)
	}
	if entry.BalancePath != "$data.total_available / 500000" {
		t.Errorf("balance-path = %q", entry.BalancePath)
	}
	if entry.BalanceMethod != "POST" {
		t.Errorf("balance-method = %q, want POST (normalized upper)", entry.BalanceMethod)
	}
	if entry.BalanceToken != "acct-token" {
		t.Errorf("balance-token = %q", entry.BalanceToken)
	}
}

func TestV8ExpandGroupsAllowsBalanceFields(t *testing.T) {
	raw := []byte(`config-version: 8
api-keys:
  openai-compatibility:
    - name: relay
      base-url: https://relay.example/v1
      balance-url: https://relay.example/api/usage/token
      balance-path: "data.total_available / 500000"
      balance-method: GET
      balance-token: acct-token
      keys:
        - api-key: sk-1
`)
	normalized, _, errNormalize := NormalizeConfigLayout(raw, false)
	if errNormalize != nil {
		t.Fatalf("NormalizeConfigLayout() error = %v", errNormalize)
	}
	dumped := string(normalized)
	for _, want := range []string{
		"balance-url:", "balance-path:", "balance-method:", "balance-token:",
	} {
		if !strings.Contains(dumped, want) {
			t.Errorf("normalized v8 config missing %q:\n%s", want, dumped)
		}
	}
	cfg, errParse := ParseConfigBytes(normalized)
	if errParse != nil {
		t.Fatalf("ParseConfigBytes(normalized) error = %v", errParse)
	}
	if len(cfg.OpenAICompatibility) != 1 {
		t.Fatalf("normalized providers = %d, want 1", len(cfg.OpenAICompatibility))
	}
	if cfg.OpenAICompatibility[0].BalanceURL != "https://relay.example/api/usage/token" {
		t.Errorf("normalized balance-url = %q", cfg.OpenAICompatibility[0].BalanceURL)
	}
}
