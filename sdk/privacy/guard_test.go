package privacy

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
)

func empty(_ context.Context, texts []string) ([][]Span, error) {
	batch := make([][]Span, len(texts))
	for i := range batch {
		batch[i] = []Span{}
	}
	return batch, nil
}

const sample = `{"model":"secretword","messages":[{"content":"😀secretword sk-1234567890abcdef password='two words' Bearer abc.def.ghi"},{"content":[{"type":"text","text":"secretword","signature":"secretword"},{"type":"image","source":{"data":"secretword"}}],"tool_calls":[{"id":"secretword","function":{"arguments":"{\"foo\":\"secretword\",\"password\":\"1234\"}"}}]}]}`

func TestRules(t *testing.T) {
	g := New(Config{Keywords: []string{"secretword", "sk-123"}}, empty)
	b, m, r, err := g.Protect(t.Context(), "chat", []byte(sample), true)
	if err != nil || m != nil || r.Status != "complete" {
		t.Fatalf("%v %v", err, r)
	}
	v := ojson.ParseBytes(b)
	for _, path := range []string{"model", "messages.1.content.0.signature", "messages.1.content.1.source.data", "messages.1.tool_calls.0.id"} {
		if v.Get(path).Str != "secretword" {
			t.Fatal(path)
		}
	}
	if v.Get("messages.0.content").Str != "😀[REDACTED] [REDACTED] password=[REDACTED] Bearer [REDACTED]" || v.Get("messages.1.tool_calls.0.function.arguments").Str != `{"foo":"[REDACTED]","password":"[REDACTED]"}` {
		t.Fatal(string(b))
	}
	// Unknown fields, duplicate keys, invalid nested JSON and empty payloads are
	// masked or passed through instead of being rejected (Magpie-style).
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{}`, `{}`},
		{`{"messages":[{"content":"bogus"}],"messages":[{"content":"secretword"}]}`, `[REDACTED]`},
		{`{"messages":[{"content":"a","tool_calls":[{"function":{"arguments":"{ secretword"}}]}]}`, `[REDACTED]`},
		{`{"messages":[{"content":[{"type":"bogus","value":"secretword"}]}]}`, `[REDACTED]`},
	} {
		got, _, _, err := g.Protect(t.Context(), "chat", []byte(tc.body), true)
		if err != nil || !strings.Contains(string(got), tc.want) {
			t.Fatalf("body=%s got=%s err=%v", tc.body, got, err)
		}
	}
	// Non-JSON bodies are masked as plain text.
	plain, _, report, err := g.Protect(t.Context(), "chat", []byte("token secretword"), true)
	if err != nil || report.Status != "complete" || string(plain) != "token [REDACTED]" {
		t.Fatalf("plain=%s report=%+v err=%v", plain, report, err)
	}
}
func TestMerge(t *testing.T) {
	g := New(Config{Keywords: []string{"abc"}, Thresholds: map[string]float64{"private_person": .8}}, empty)
	h := g.matches("XabcYz", []Span{{0, 5, "private_person", .9}, {5, 6, "private_person", .7}}, false)
	if len(h) != 1 || h[0].Start != 0 || h[0].End != 5 || h[0].Category != "keyword" {
		t.Fatal(h)
	}
}
func TestIsolation(t *testing.T) {
	g := New(Config{Keywords: []string{"张伟"}, Restore: true}, empty)
	protect := func() (string, *Mapping) {
		b, m, _, err := g.Protect(t.Context(), "responses", []byte(`{"input":"张伟 张伟"}`), true)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Fields(ojson.GetBytes(b, "input").Str)
		if parts[0] != parts[1] || len(parts[0]) != 30 {
			t.Fatal(parts)
		}
		return parts[0], m
	}
	token, a := protect()
	_, b := protect()
	payload := []byte(fmt.Sprintf(`{"id":%q,"content":[{"text":%q}]}`, token, token))
	if string(b.Stream().JSON(payload)) != string(payload) || ojson.GetBytes(a.Stream().JSON(payload), "content.0.text").Str != "张伟" || ojson.GetBytes(a.Stream().JSON(payload), "id").Str != token {
		t.Fatal("mapping isolation")
	}
	line := func(id string, index int, v string) string {
		return fmt.Sprintf("data: {\"id\":%q,\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":%d,\"function\":{\"arguments\":%q}}]}}]}\n", id, index, v)
	}
	for _, tc := range []struct {
		id      string
		index   int
		restore bool
	}{{"a", 1, true}, {"a", 2, false}, {"b", 1, false}} {
		s := a.Stream()
		first := line("a", 1, token[:7])
		second := line(tc.id, tc.index, token[7:])
		got := s.Line(first) + s.Line(second) + s.Flush()
		if strings.Contains(got, "张伟") != tc.restore || !tc.restore && got != first+second {
			t.Fatal(got)
		}
	}
	a.expires = time.Time{}
	if string(a.Stream().JSON(payload)) != string(payload) {
		t.Fatal("expired")
	}
}
func TestInvalidOffsets(t *testing.T) {
	detect := func(context.Context, []string) ([][]Span, error) { return [][]Span{{{1, 4, "private_person", 1}}}, nil }
	// Default mode degrades to rule-only masking and never rejects.
	g := New(Config{Keywords: []string{"a"}}, detect)
	b, _, report, err := g.Protect(t.Context(), "completion", []byte(`{"prompt":"😀a"}`), false)
	if err != nil || report.Status != "incomplete" || !strings.Contains(string(b), "[REDACTED]") {
		t.Fatal(string(b), report, err)
	}
	// Strict mode fails closed unless degradation is explicitly allowed.
	strict := New(Config{Strict: true, Keywords: []string{"a"}}, detect)
	if b, _, report, err := strict.Protect(t.Context(), "completion", []byte(`{"prompt":"😀a"}`), false); err != ErrScan || b != nil || report.Status != "rejected" {
		t.Fatal(string(b), report, err)
	}
	degraded := New(Config{Strict: true, AllowDegraded: true, Keywords: []string{"a"}}, detect)
	b, _, report, err = degraded.Protect(t.Context(), "completion", []byte(`{"prompt":"😀a"}`), false)
	if err != nil || report.Status != "incomplete" || !strings.Contains(string(b), "[REDACTED]") {
		t.Fatal(string(b), report, err)
	}
}

func TestScanFailureDegradesByDefault(t *testing.T) {
	detect := func(context.Context, []string) ([][]Span, error) { return nil, ErrScan }
	g := New(Config{Keywords: []string{"secretword"}}, detect)
	b, _, report, err := g.Protect(t.Context(), "chat", []byte(`{"messages":[{"content":"secretword"}]}`), false)
	if err != nil || report.Status != "incomplete" || !strings.Contains(string(b), "[REDACTED]") {
		t.Fatal(string(b), report, err)
	}
	strict := New(Config{Strict: true, Keywords: []string{"secretword"}}, detect)
	if b, _, report, err := strict.Protect(t.Context(), "chat", []byte(`{"messages":[{"content":"secretword"}]}`), false); err != ErrScan || b != nil || report.Status != "rejected" {
		t.Fatal(string(b), report, err)
	}
}

func TestUnknownFieldsAndStrictFormat(t *testing.T) {
	g := New(Config{Keywords: []string{"secretword"}}, empty)
	body := []byte(`{"messages":[{"content":"secretword","new_field":{"deep":"secretword"}}],"custom":"secretword"}`)
	b, _, _, err := g.Protect(t.Context(), "chat", body, false)
	if err != nil || strings.Count(string(b), "[REDACTED]") != 3 {
		t.Fatal(string(b), err)
	}
	// Strict mode still rejects structurally invalid payloads.
	strict := New(Config{Strict: true, Keywords: []string{"secretword"}}, empty)
	if _, _, _, err := strict.Protect(t.Context(), "chat", []byte(`{not json`), false); err != ErrFormat {
		t.Fatal(err)
	}
}

const realBody = `{"messages":[{"content":"😀请联系张伟，收货地址：北京市海淀区中关村大街 27 号。"},{"content":"My name is Alice Johnson."}]}`

func realGuard(t testing.TB) *Guard {
	dir := os.Getenv("PRIVACY_MODEL")
	if dir == "" {
		t.Skip("set PRIVACY_MODEL for offline integration")
	}
	return New(Config{ModelDir: dir}, nil)
}
func TestAstrLink(t *testing.T) {
	g := realGuard(t)
	body, _, r, err := g.Protect(t.Context(), "chat", []byte(realBody), false)
	if err != nil || r.Counts["private_person"] != 2 || r.Counts["private_address"] != 1 || ojson.GetBytes(body, "messages.0.content").Str != "😀请联系[REDACTED]，收货地址：[REDACTED]。" || strings.Contains(string(body), "Alice") {
		t.Fatal(err, r, string(body))
	}
}
func BenchmarkProtect(b *testing.B) {
	for _, mode := range []string{"rules", "astrlink"} {
		b.Run(mode, func(b *testing.B) {
			g := New(Config{}, empty)
			if mode == "astrlink" {
				g = realGuard(b)
			}
			for b.Loop() {
				if _, _, _, err := g.Protect(b.Context(), "chat", []byte(realBody), false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
