package sanitize

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecordsAddListFilterSummary(t *testing.T) {
	SetRecordsDir(filepath.Join(t.TempDir(), "records"))
	t.Cleanup(func() {
		_ = Clear()
		SetRecordsDir("")
	})

	now := time.Now()
	r := Add(Record{
		Time:  now,
		Path:  "/v1/chat/completions",
		Model: "gpt-5",
		N:     3,
		Values: []Value{
			{Placeholder: "{{EMAIL_aaaaaaaa}}", Kind: "EMAIL", By: "rule", Head: "a", Len: 12, N: 1},
			{Placeholder: "{{EMAIL_aaaaaaaa}}", Kind: "EMAIL", By: "known", Head: "a", Len: 12, N: 1},
			{Placeholder: "{{API_KEY_bbbbbbbb}}", Kind: "API_KEY", By: "rule", Head: "sk-", Len: 30, N: 1},
		},
	})
	if r.Key == 0 {
		t.Fatal("record key not assigned")
	}
	if len(r.Values) != 2 || r.Values[0].N != 2 {
		t.Fatalf("values were not merged: %+v", r.Values)
	}

	Restored(r.Key, map[string]int{"{{EMAIL_aaaaaaaa}}": 2}, 1)

	recs, more := List(0, 10, Filter{})
	if more || len(recs) != 1 || recs[0].Key != r.Key {
		t.Fatalf("list = %+v more=%v", recs, more)
	}
	if recs[0].Restored != 2 || recs[0].Unresolved != 1 {
		t.Fatalf("restore counts lost: %+v", recs[0])
	}

	if got, _ := List(0, 10, Filter{Kind: "API_KEY"}); len(got) != 1 {
		t.Fatalf("kind filter dropped the record: %+v", got)
	}
	if got, _ := List(0, 10, Filter{Kind: "PHONE"}); len(got) != 0 {
		t.Fatalf("kind filter kept an unrelated record: %+v", got)
	}
	if got, _ := List(0, 10, Filter{By: "rule"}); len(got) != 1 {
		t.Fatalf("by filter dropped the record: %+v", got)
	}
	if got, _ := List(0, 10, Filter{Blocked: true}); len(got) != 0 {
		t.Fatalf("blocked filter kept a non-blocked record: %+v", got)
	}

	sum := Summary(7)
	if sum.Requests != 1 || sum.N != 3 || sum.Distinct != 2 {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.PutBack != 2 || sum.NotPutBack != 1 {
		t.Fatalf("summary restore counts = %+v", sum)
	}
	if len(sum.Kinds) != 2 || sum.Kinds[0].N != 2 {
		t.Fatalf("summary kinds = %+v", sum.Kinds)
	}

	got, ok := Get(r.Key)
	if !ok || got.Key != r.Key {
		t.Fatalf("get = %+v %v", got, ok)
	}
	if err := Clear(); err != nil {
		t.Fatal(err)
	}
	if recs, _ := List(0, 10, Filter{}); len(recs) != 0 {
		t.Fatalf("clear left records: %+v", recs)
	}
}

func TestRecordsPersistAcrossReads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "records")
	SetRecordsDir(dir)
	t.Cleanup(func() {
		_ = Clear()
		SetRecordsDir("")
	})
	_ = Clear()

	r := Add(Record{
		N:      1,
		Values: []Value{{Placeholder: "{{PHONE_cccccccc}}", Kind: "PHONE", By: "rule", Len: 11, N: 1}},
	})
	records.mu.Lock()
	records.recent = nil // force a disk read
	records.mu.Unlock()

	recs, _ := List(0, 10, Filter{})
	if len(recs) != 1 || recs[0].Key != r.Key || recs[0].Values[0].Kind != "PHONE" {
		t.Fatalf("disk read lost the record: %+v", recs)
	}
}
