package usagestore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestRecorderPersistsPublishedUsageRecords(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "usage.sqlite")
	recorder := NewRecorder(func() (*Store, error) { return Open(storePath) }, nil)
	recorder.SetEnabled(true)
	RegisterRecorder(recorder)
	t.Cleanup(func() {
		UnregisterRecorder(recorder)
	})

	coreusage.PublishRecord(context.Background(), coreusage.Record{
		Provider:    "openai",
		Model:       "gpt-4o",
		Alias:       "gpt-4o-alias",
		RequestID:   "req-1",
		RequestedAt: time.Now(),
		Latency:     120 * time.Millisecond,
		Detail: coreusage.Detail{
			InputTokens:  10,
			OutputTokens: 5,
			TotalTokens:  15,
		},
	})

	deadline := time.Now().Add(3 * time.Second)
	var events int64
	for time.Now().Before(deadline) {
		store := recorder.Store()
		if store != nil {
			counted, _, errCount := store.Counts(context.Background())
			if errCount == nil && counted > 0 {
				events = counted
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if events == 0 {
		t.Fatal("recorder did not persist published usage record")
	}

	summary, errSummary := recorder.Store().UsageSummary(context.Background(), UsageSummaryFilter{})
	if errSummary != nil {
		t.Fatalf("UsageSummary: %v", errSummary)
	}
	if summary.TotalRequests != 1 || summary.TotalTokens != 15 {
		t.Fatalf("summary = %+v, want 1 request / 15 tokens", summary)
	}
}

func TestEventFromRecordFlattensTokenFields(t *testing.T) {
	event := EventFromRecord(context.Background(), coreusage.Record{
		Provider:    "claude",
		Model:       "claude-sonnet-4",
		Alias:       "claude-sonnet-4",
		RequestID:   "req-2",
		RequestedAt: time.Now(),
		Detail: coreusage.Detail{
			InputTokens:         100,
			OutputTokens:        40,
			ReasoningTokens:     10,
			CacheReadTokens:     20,
			CacheCreationTokens: 5,
			TotalTokens:         165,
		},
	}, nil)
	if event.RequestedModel != "claude-sonnet-4" || event.ResolvedModel != "claude-sonnet-4" {
		t.Fatalf("model fields = %q/%q", event.RequestedModel, event.ResolvedModel)
	}
	if event.CachedTokens != 20 || event.CacheTokens != 5 {
		t.Fatalf("cache tokens = %d/%d, want 20/5", event.CachedTokens, event.CacheTokens)
	}
	if event.TotalTokens != 165 {
		t.Fatalf("total tokens = %d, want 165", event.TotalTokens)
	}
	if event.EventHash == "" {
		t.Fatal("event hash is empty")
	}
}
