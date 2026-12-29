package privacy

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
)

// Stream is scoped to one authenticated response. Incomplete markers are held
// only within one logical message/content/tool stream. Frames are not released
// until no earlier partial frame is waiting, so wire order is preserved.
type Stream struct {
	mapping *Mapping
	pending map[string]*pendingMarker
	queue   []*frame
	size    int
	message string
}
type frame struct {
	doc            *ojson.Doc
	prefix, suffix string
	raw            string
}
type pendingMarker struct {
	text  string
	parts []*framePart
}
type framePart struct {
	frame *frame
	path  string
	start int
	n     int
}

func (m *Mapping) Stream() *Stream {
	return &Stream{mapping: m, pending: map[string]*pendingMarker{}}
}

func (s *Stream) restore(text string, encoded bool) string {
	return marker.ReplaceAllStringFunc(text, func(token string) string {
		value := s.mapping.restore(token)
		if encoded && value != token {
			b, err := json.Marshal(value)
			if err == nil && len(b) >= 2 {
				return string(b[1 : len(b)-1])
			}
			return token
		}
		return value
	})
}
func (s *Stream) isComplete(token string) bool {
	_, ok := s.mapping.values[token]
	return len(token) == 30 && ok
}

// field restores complete markers and records a trailing prefix only for this
// logical stream. The next delta for the same stream may consume that prefix.
func (s *Stream) field(f *frame, path, key string, encoded bool) {
	doc := f.doc
	v := doc.Get(path)
	if v.Type != ojson.String {
		return
	}
	original := v.Str
	if key == "" {
		if t := s.restore(original, encoded); t != original {
			_ = doc.Set(path, t)
		}
		return
	}
	p := s.pending[key]
	if p != nil {
		combined := p.text + original
		if len(combined) >= 30 && s.isComplete(combined[:30]) {
			take := 30 - len(p.text)
			for _, part := range p.parts {
				old := part.frame.doc.Get(part.path).Str
				if part.start >= 0 && part.start+part.n <= len(old) {
					_ = part.frame.doc.Set(part.path,
						old[:part.start]+old[part.start+part.n:])
				}
			}
			rest := original[take:]
			_ = doc.Set(path, s.restore(combined[:30], encoded)+rest)
			delete(s.pending, key)
			original = rest
		} else if len(combined) < 30 && s.mayBePrefix(combined) {
			p.parts = append(p.parts, &framePart{f, path, len(original) - len(original), len(original)})
			// The whole delta is the next fragment of this marker.
			p.text = combined
			_ = doc.Set(path, "")
			return
		} else {
			// This is not a continuation; leave the old prefix literal.
			delete(s.pending, key)
		}
	}
	t := s.restore(original, encoded)
	if t != original {
		_ = doc.Set(path, t)
	}
	s.track(f, path, key, t)
}

func (s *Stream) mayBePrefix(text string) bool {
	if text == "" {
		return false
	}
	for token := range s.mapping.values {
		if strings.HasPrefix(token, text) {
			return true
		}
	}
	return false
}
func (s *Stream) track(f *frame, path, key, text string) {
	at := strings.LastIndexByte(text, '[')
	if at < 0 || len(text)-at >= 30 {
		return
	}
	suffix := strings.IndexByte(text[at:], '[')
	_ = suffix
	if !s.mayBePrefix(text[at:]) {
		return
	}
	s.pending[key] = &pendingMarker{
		text:  text[at:],
		parts: []*framePart{{f, path, at, len(text) - at}},
	}
}

func (s *Stream) fields(f *frame, stream bool) (boundary bool) {
	d := f.doc
	if d.Get("error").Exists() || !time.Now().Before(s.mapping.expires) {
		clear(s.pending)
		return true
	}
	for i, c := range d.Get("choices").Array() {
		base := "choices." + strconv.Itoa(i)
		choice := ""
		if stream && c.Get("index").Exists() && d.Get("id").Str != "" {
			choice = "chat:" + d.Get("id").Str + ":" + c.Get("index").Raw
		}
		if c.Get("delta.role").Exists() {
			s.clearPrefix(choice)
		}
		s.field(f, base+".text", choice, false)
		s.field(f, base+".message.content", "", false)
		s.field(f, base+".delta.content", choice, false)
		for _, mode := range []string{"message", "delta"} {
			for j, tool := range c.Get(mode + ".tool_calls").Array() {
				key := ""
				if choice != "" && tool.Get("index").Exists() {
					key = choice + ":tool:" + tool.Get("index").Raw
					if tool.Get("id").Str != "" {
						delete(s.pending, key)
					}
				}
				s.field(f, base+"."+mode+".tool_calls."+strconv.Itoa(j)+".function.arguments", key, true)
			}
		}
		if c.Get("finish_reason").Str != "" {
			s.clearPrefix(choice)
			return true
		}
	}
	for i := range d.Get("content").Array() {
		s.field(f, "content."+strconv.Itoa(i)+".text", "", false)
	}
	for i, item := range d.Get("output").Array() {
		base := "output." + strconv.Itoa(i)
		for j := range item.Get("content").Array() {
			s.field(f, base+".content."+strconv.Itoa(j)+".text", "", false)
		}
		s.field(f, base+".arguments", "", true)
	}
	for i, c := range d.Get("candidates").Array() {
		for j := range c.Get("content.parts").Array() {
			s.field(f, "candidates."+strconv.Itoa(i)+".content.parts."+strconv.Itoa(j)+".text", "", false)
		}
	}
	if !stream {
		return true
	}
	switch d.Get("type").Str {
	case "message_start":
		clear(s.pending)
		s.message = d.Get("message.id").Str
		return true
	case "message_stop", "content_block_stop":
		clear(s.pending)
		return true
	case "content_block_start":
		s.clearPrefix("block:" + s.message + ":")
		return true
	case "content_block_delta":
		for _, field := range []string{"text", "partial_json"} {
			key := ""
			if s.message != "" && d.Get("index").Exists() {
				key = "block:" + s.message + ":" + d.Get("index").Raw + ":" + field
			}
			s.field(f, "delta."+field, key, field == "partial_json")
		}
	case "response.output_text.delta", "response.function_call_arguments.delta":
		key := ""
		if id := d.Get("item_id").Str; id != "" {
			key = d.Get("type").Str + ":" + id + ":" + d.Get("content_index").Raw
		}
		s.field(f, "delta", key, d.Get("type").Str == "response.function_call_arguments.delta")
	case "response.completed", "response.failed", "response.created":
		clear(s.pending)
		return true
	}
	return false
}

func (s *Stream) clearPrefix(key string) {
	if key == "" {
		clear(s.pending)
		return
	}
	for k := range s.pending {
		if strings.HasPrefix(k, key) {
			delete(s.pending, k)
		}
	}
}

func (s *Stream) JSON(body []byte) []byte {
	if !ojson.ValidBytes(body) {
		return body
	}
	d := ojson.NewDoc(body)
	f := &frame{doc: d, raw: string(body)}
	s.fields(f, false)
	return d.Bytes()
}

// Line consumes one complete single-data-line SSE record. Frame ordering is
// preserved when a partial marker delays delivery; other streams never supply
// bytes to complete it.
func (s *Stream) Line(line string) string {
	f := &frame{raw: line}
	if strings.HasPrefix(line, "data:") {
		payload := strings.TrimSpace(line[5:])
		if ojson.Valid(payload) && ojson.Parse(payload).IsObject() {
			start := strings.Index(line, payload)
			f.prefix = line[:start]
			f.suffix = line[start+len(payload):]
			f.doc = ojson.NewDocString(payload)
		} else if strings.TrimSpace(line) != "" {
			clear(s.pending)
		}
	}
	if f.doc != nil {
		s.fields(f, true)
	}
	s.queue = append(s.queue, f)
	s.size += len(line)
	if len(s.pending) == 0 {
		return s.release()
	}
	if s.size > 65536 || len(s.queue) > 256 {
		clear(s.pending)
		return s.release()
	}
	return ""
}
func (s *Stream) release() string {
	if len(s.queue) == 0 {
		return ""
	}
	var out bytes.Buffer
	for _, f := range s.queue {
		if f.doc == nil {
			out.WriteString(f.raw)
		} else {
			out.WriteString(f.prefix)
			out.Write(f.doc.Bytes())
			out.WriteString(f.suffix)
		}
	}
	s.queue = nil
	s.size = 0
	return out.String()
}
func (s *Stream) Flush() string {
	clear(s.pending)
	return s.release()
}
