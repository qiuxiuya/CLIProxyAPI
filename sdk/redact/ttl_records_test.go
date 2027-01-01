package redact_test

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/redact"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/sanitize"
)

// TestMaskingRecordsKeptAfterRawValueExpires pins the split: once a masked
// value's TTL elapses the raw value is gone from memory, while the masking
// record (placeholder, kind, hint, counts) is still there.
func TestMaskingRecordsKeptAfterRawValueExpires(t *testing.T) {
	secret := "sk-proj-RECORDTEST-" + "abcdef123456"
	masked, hits := redact.Mask("key "+secret, redact.Options{Secrets: true})
	if hits == 0 {
		t.Fatalf("value was not masked: %q", masked)
	}
	placeholder := firstPlaceholder(t, masked)
	head, n := redact.Hint("SECRET", secret)
	sanitize.Add(sanitize.Record{
		Path: "/v1/chat/completions",
		N:    hits,
		Values: []sanitize.Value{{
			Placeholder: placeholder,
			Kind:        "SECRET",
			By:          "rule",
			Head:        head,
			Len:         n,
			N:           hits,
		}},
	})

	if got, ok := redact.Value(placeholder); !ok || got != secret {
		t.Fatalf("raw value should be held right after masking: %q ok=%v", got, ok)
	}

	// The record exists right away.
	assertRecordHasPlaceholder(t, placeholder)

	// Wait for the TTL through the public clock hook if the test binary exposes
	// one; otherwise, exercise the purge by masking and reading again.
	redact.ExpireValuesForTest(6 * time.Minute)

	if _, ok := redact.Value(placeholder); ok {
		t.Fatal("raw value should be gone after the TTL elapses")
	}
	if got := redact.Restore(masked, false); got != masked {
		t.Fatalf("restore after TTL = %q, want placeholder unchanged", got)
	}
	// The masking record survives the raw value.
	assertRecordHasPlaceholder(t, placeholder)
}

func firstPlaceholder(t *testing.T, s string) string {
	t.Helper()
	start := -1
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '{' && s[i+1] == '{' {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("no placeholder in %q", s)
	}
	end := -1
	for i := start; i+1 < len(s); i++ {
		if s[i] == '}' && s[i+1] == '}' {
			end = i + 2
			break
		}
	}
	if end < 0 {
		t.Fatalf("unterminated placeholder in %q", s)
	}
	return s[start:end]
}

func assertRecordHasPlaceholder(t *testing.T, placeholder string) {
	t.Helper()
	list, _ := sanitize.List(0, 50, sanitize.Filter{})
	for _, r := range list {
		for _, v := range r.Values {
			if v.Placeholder == placeholder {
				return
			}
		}
	}
	t.Fatalf("masking record for %s not found in %+v", placeholder, list)
}
