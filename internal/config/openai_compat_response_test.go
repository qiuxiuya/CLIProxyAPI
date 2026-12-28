package config

import (
	"testing"

	"github.com/MoeForge/moego/json"
	"gopkg.in/yaml.v3"
)

func TestOpenAICompatibilityResponseYAMLDecoding(t *testing.T) {
	const yamlConfig = `
openai-compatibility:
  - name: test-provider
    base-url: https://example.invalid/v1
    response: true
    models:
      - name: responses-model
        alias: responses-alias
        response: true
      - name: legacy-model
        alias: legacy-alias
`
	var cfg Config
	if errDecode := yaml.Unmarshal([]byte(yamlConfig), &cfg); errDecode != nil {
		t.Fatalf("yaml decode error: %v", errDecode)
	}
	if len(cfg.OpenAICompatibility) != 1 {
		t.Fatalf("OpenAICompatibility len = %d, want 1", len(cfg.OpenAICompatibility))
	}
	entry := cfg.OpenAICompatibility[0]
	if !entry.Response {
		t.Fatalf("provider Response = false, want true")
	}
	if len(entry.Models) != 2 {
		t.Fatalf("models len = %d, want 2", len(entry.Models))
	}
	if !entry.Models[0].Response {
		t.Fatalf("models[0].Response = false, want true")
	}
	if entry.Models[1].Response {
		t.Fatalf("models[1].Response = true, want default false")
	}
}

func TestOpenAICompatibilityResponseJSONDecoding(t *testing.T) {
	const jsonConfig = `{
		"openai-compatibility": [
			{
				"name": "test-provider",
				"response": true,
				"models": [
					{"name": "model-true", "alias": "alias-true", "response": true},
					{"name": "model-false", "alias": "alias-false", "response": false}
				]
			}
		]
	}`
	var cfg Config
	if errDecode := json.Unmarshal([]byte(jsonConfig), &cfg); errDecode != nil {
		t.Fatalf("json decode error: %v", errDecode)
	}
	entry := cfg.OpenAICompatibility[0]
	if !entry.Response || !entry.Models[0].Response || entry.Models[1].Response {
		t.Fatalf("unexpected response decode: %+v", entry)
	}
}

func TestOpenAICompatibilityResponseV8GroupAccepted(t *testing.T) {
	raw := []byte(`config-version: 8
api-keys:
  openai-compatibility:
    - name: compat
      base-url: https://example.invalid/v1
      response: true
      keys:
        - api-key: key-1
`)
	cfg, err := ParseConfigBytes(raw)
	if err != nil {
		t.Fatalf("ParseConfigBytes error: %v", err)
	}
	if len(cfg.OpenAICompatibility) != 1 || !cfg.OpenAICompatibility[0].Response {
		t.Fatalf("v8 group response not preserved: %+v", cfg.OpenAICompatibility)
	}
}
