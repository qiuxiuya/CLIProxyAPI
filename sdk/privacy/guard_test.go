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
	for _, bad := range []string{`{}`, `{"messages":[],"messages":[{"content":"x"}]}`, `{"messages":[{"content":"a","tool_calls":[{"function":{"arguments":"{"}}]}]}`, `{"messages":[{"content":[{"type":"bogus","value":"foo"}]}]}`} {
		if b, _, _, err := g.Protect(t.Context(), "chat", []byte(bad), true); err == nil || b != nil {
			t.Fatal(bad)
		}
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
	for _, allow := range []bool{true, false} {
		g := New(Config{AllowDegraded: allow, Keywords: []string{"a"}}, func(context.Context, []string) ([][]Span, error) { return [][]Span{{{1, 4, "private_person", 1}}}, nil })
		b, _, report, err := g.Protect(t.Context(), "completion", []byte(`{"prompt":"😀a"}`), false)
		if (err == nil) != allow || report.Status != "incomplete" || allow && !strings.Contains(string(b), "[REDACTED]") {
			t.Fatal(report, err)
		}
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
