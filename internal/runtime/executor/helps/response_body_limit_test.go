package helps

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadAllBoundedReturnsPayloadWithinLimit(t *testing.T) {
	payload := []byte("hello upstream")
	got, err := ReadAllBounded(bytes.NewReader(payload), 64)
	if err != nil {
		t.Fatalf("ReadAllBounded() error = %v, want nil", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("ReadAllBounded() = %q, want %q", got, payload)
	}
}

func TestReadAllBoundedAcceptsPayloadAtExactLimit(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 64)
	got, err := ReadAllBounded(bytes.NewReader(payload), 64)
	if err != nil {
		t.Fatalf("ReadAllBounded() error = %v, want nil", err)
	}
	if len(got) != 64 {
		t.Fatalf("len = %d, want 64", len(got))
	}
}

func TestReadAllBoundedRejectsPayloadOverLimit(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 65)
	got, err := ReadAllBounded(bytes.NewReader(payload), 64)
	if err == nil {
		t.Fatal("ReadAllBounded() error = nil, want size error")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want message mentioning the limit", err)
	}
	if len(got) > 64 {
		t.Fatalf("returned %d bytes, want at most 64", len(got))
	}
}

func TestReadAllBoundedDefaultsToFallbackWhenLimitNotPositive(t *testing.T) {
	// A non-positive limit must never turn into an unbounded read.
	payload := bytes.Repeat([]byte("a"), 32)
	for _, limit := range []int64{0, -1} {
		got, err := ReadAllBounded(bytes.NewReader(payload), limit)
		if err != nil {
			t.Fatalf("limit %d: error = %v, want nil", limit, err)
		}
		if len(got) != len(payload) {
			t.Fatalf("limit %d: len = %d, want %d", limit, len(got), len(payload))
		}
	}
}
