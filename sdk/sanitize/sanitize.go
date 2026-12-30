// Package sanitize is the shared configuration and request/response helpers
// for outbound masking and placeholder restoration. The masking rules live in
// sdk/redact, adapted from Magpie's privacy masking.
package sanitize

import (
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
)

// Config controls outbound request masking and response restoration.
// Behavior follows Magpie's privacy masking: secrets, personal data and the
// user's own words are sent to upstream providers as placeholders, and the
// placeholders are restored in the response.
type Config struct {
	// Enabled turns the sanitize middleware on.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Secrets masks API keys, private keys, tokens and passwords.
	Secrets bool `yaml:"secrets" json:"secrets"`
	// Personal masks emails, phone numbers, ID and bank card numbers.
	Personal bool `yaml:"personal" json:"personal"`
	// Words are the user's own terms to mask (names, codenames, hosts).
	Words []string `yaml:"words" json:"words"`
	// WordsAnyCase matches Words in any case.
	WordsAnyCase bool `yaml:"words-any-case" json:"words-any-case"`
	// WordsWhole matches Words only as whole words.
	WordsWhole bool `yaml:"words-whole" json:"words-whole"`
	// Rules are the user's own masking rules (prefix or regular expression).
	Rules []redact.Rule `yaml:"rules" json:"rules"`
	// Kinds turns individual personal-data categories on or off.
	Kinds map[string]bool `yaml:"kinds" json:"kinds"`
	// Actions overrides what is done with a value kind ("warn" or "block").
	Actions map[string]string `yaml:"actions" json:"actions"`
	// Allow lists values sent as written, in any case.
	Allow []string `yaml:"allow" json:"allow"`
	// Shape sends keys as made-up keys of their form instead of placeholders.
	Shape bool `yaml:"shape" json:"shape"`
	// NoRestore disables putting placeholders back in responses.
	NoRestore bool `yaml:"no-restore" json:"no-restore"`
	// MaxBytes is the largest request body sanitized; larger bodies pass through.
	MaxBytes int `yaml:"max-bytes" json:"max-bytes"`
	// Strict fails closed for malformed or oversized request bodies.
	Strict bool `yaml:"strict" json:"strict"`

	// Model enables the local AstrLink Guard detector, which finds names and
	// addresses that the deterministic rules miss.
	Model bool `yaml:"model" json:"model"`
	// ModelDir is where the pinned model files live. Empty uses the default
	// cache location (CLIPROXY_HOME/model or the user cache).
	ModelDir string `yaml:"model-dir" json:"model-dir"`
	// MinScore is the minimum confidence a model find needs (default 0.8).
	MinScore float64 `yaml:"min-score" json:"min-score"`
	// TimeoutMS bounds how long a request waits for the local model.
	TimeoutMS int `yaml:"timeout-ms" json:"timeout-ms"`
	// AllowDegraded keeps requests flowing with rule-only masking when the
	// local model is unavailable or times out. With it false, a model that
	// cannot be read fails the request closed.
	AllowDegraded bool `yaml:"allow-degraded" json:"allow-degraded"`
}

// Options returns the redact.Options described by the configuration.
// When enabled with no explicit selector, secrets are masked by default.
func (c Config) Options() redact.Options {
	secrets, personal := c.Secrets, c.Personal
	if !secrets && !personal && len(c.Words) == 0 {
		secrets = true
	}
	o := redact.Options{
		Secrets:      secrets,
		Personal:     personal,
		Words:        append([]string(nil), c.Words...),
		WordsAnyCase: c.WordsAnyCase,
		WordsWhole:   c.WordsWhole,
		Rules:        append([]redact.Rule(nil), c.Rules...),
		Kinds:        cloneMap(c.Kinds),
		Actions:      cloneMap(c.Actions),
		Allow:        append([]string(nil), c.Allow...),
		Shape:        c.Shape,
	}
	if c.Model && (secrets || personal) {
		o.Model = c.modelDetector()
		o.MinScore = c.EffectiveMinScore()
		o.ModelGeneration = ModelName
		o.NamesByModel = true
	}
	return o
}

// modelDetector builds the redact.Model for the configured local detector,
// bounded by the configured timeout.
func (c Config) modelDetector() redact.Model {
	detect := Detector(c.ModelDir, c.EffectiveMinScore())
	timeout := c.EffectiveTimeout()
	return func(texts []string) [][]redact.Found {
		return runWithTimeout(detect, texts, timeout)
	}
}

// runWithTimeout invokes f and gives up after timeout, returning empty spans
// for every text so the rules still mask the request.
func runWithTimeout(f redact.Model, texts []string, timeout time.Duration) [][]redact.Found {
	type result struct{ spans [][]redact.Found }
	ch := make(chan result, 1)
	go func() {
		defer func() { _ = recover() }()
		ch <- result{spans: f(texts)}
	}()
	empty := make([][]redact.Found, len(texts))
	if timeout <= 0 {
		r := <-ch
		if len(r.spans) != len(texts) {
			return empty
		}
		return r.spans
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if len(r.spans) != len(texts) {
			return empty
		}
		return r.spans
	case <-timer.C:
		return empty
	}
}

// EffectiveMinScore returns the model threshold, defaulting to 0.8.
func (c Config) EffectiveMinScore() float64 {
	if c.MinScore <= 0 {
		return 0.8
	}
	return c.MinScore
}

// EffectiveTimeout returns the model wait budget.
func (c Config) EffectiveTimeout() time.Duration {
	if c.TimeoutMS <= 0 {
		return 2 * time.Second
	}
	return time.Duration(c.TimeoutMS) * time.Millisecond
}

// Wanted reports whether the configuration asks for any masking.
func (c Config) Wanted() bool {
	if !c.Enabled {
		return false
	}
	o := c.Options()
	return o.Secrets || o.Personal || len(o.Words) > 0
}

// WantsModel reports whether the local detector should be prepared.
func (c Config) WantsModel() bool {
	return c.Enabled && c.Model && (c.Secrets || c.Personal)
}

// EffectiveMaxBytes returns the configured limit or a 4 MiB default.
func (c Config) EffectiveMaxBytes() int {
	if c.MaxBytes <= 0 {
		return 4 << 20
	}
	return c.MaxBytes
}

// Normalize tidies words, rules and allow entries in place.
func (c *Config) Normalize() {
	if c == nil {
		return
	}
	seen := make(map[string]struct{}, len(c.Words))
	words := make([]string, 0, len(c.Words))
	for _, w := range c.Words {
		w = strings.TrimSpace(w)
		if len(w) < 2 {
			continue
		}
		key := w
		if c.WordsAnyCase {
			key = strings.ToLower(key)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		words = append(words, w)
	}
	c.Words = words
	if len(c.Rules) > 0 {
		if rules, err := redact.CheckRules(c.Rules); err == nil {
			c.Rules = rules
		}
	}
	if len(c.Allow) > 0 {
		seenAllow := make(map[string]struct{}, len(c.Allow))
		allow := make([]string, 0, len(c.Allow))
		for _, v := range c.Allow {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			key := strings.ToLower(v)
			if _, ok := seenAllow[key]; ok {
				continue
			}
			seenAllow[key] = struct{}{}
			allow = append(allow, v)
		}
		c.Allow = allow
	}
}

// Body masks text in a JSON request body and returns what was masked.
func Body(body []byte, o redact.Options) ([]byte, []redact.Hit) {
	if len(body) == 0 {
		return body, nil
	}
	var hits []redact.Hit
	o.Seen = func(h redact.Hit) { hits = append(hits, h) }
	out, _ := redact.MaskJSON(body, o)
	return out, hits
}

// Text masks text and returns what was masked.
func Text(s string, o redact.Options) (string, []redact.Hit) {
	if s == "" {
		return s, nil
	}
	var hits []redact.Hit
	o.Seen = func(h redact.Hit) { hits = append(hits, h) }
	out, _ := redact.Mask(s, o)
	return out, hits
}

// Restore puts masked values back in s.
func Restore(s string, escaped bool) string { return redact.Restore(s, escaped) }

func cloneMap[V any](in map[string]V) map[string]V {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]V, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
