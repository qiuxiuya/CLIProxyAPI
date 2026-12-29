package privacy

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/ojson"
)

type field struct {
	doc    *ojson.Doc
	path   string
	secret bool
}

func (f field) set(s string) error { return f.doc.Set(f.path, s) }

type plan struct {
	root   *ojson.Doc
	texts  []string
	fields []field
	nested []func() error
}

func (p *plan) finish() ([]byte, error) {
	for _, commit := range p.nested {
		if commit() != nil {
			return nil, ErrFormat
		}
	}
	return p.root.Bytes(), nil
}
func valid(v ojson.Result, depth int) bool {
	if depth > 64 {
		return false
	}
	if !v.IsObject() && !v.IsArray() {
		return true
	}
	seen := map[string]bool{}
	for k, child := range v.All() {
		if v.IsObject() {
			if seen[k.Str] {
				return false
			}
			seen[k.Str] = true
		}
		if !valid(child, depth+1) {
			return false
		}
	}
	return true
}
func parse(protocol string, body []byte) (*plan, error) {
	if !utf8.Valid(body) || !ojson.ValidBytes(body) {
		return nil, ErrFormat
	}
	v := ojson.ParseBytes(body)
	if !v.IsObject() || !valid(v, 0) {
		return nil, ErrFormat
	}
	switch protocol {
	case "chat":
		if !v.Get("messages").IsArray() {
			return nil, ErrFormat
		}
	case "completion":
		if !v.Get("prompt").Exists() {
			return nil, ErrFormat
		}
	case "responses":
		if !v.Get("input").Exists() {
			return nil, ErrFormat
		}
	case "gemini":
		if !v.Get("contents").IsArray() {
			return nil, ErrFormat
		}
	default:
		return nil, ErrFormat
	}
	p := &plan{root: ojson.NewDoc(body)}
	if !p.walk(p.root, v, "", "root", false) || len(p.texts) == 0 {
		return nil, ErrFormat
	}
	return p, nil
}

// Context determines which strings are text, which fields are structural,
// and which are opaque transport or model metadata. Object arguments are
// deliberately open: arbitrary tool arguments are untrusted text.
var schema = map[string]map[string]string{
	"root": {
		"messages": "message", "contents": "message", "input": "content", "prompt": "text", "suffix": "text",
		"system": "content", "instructions": "text", "systemInstruction": "message", "system_instruction": "message",
		"tools": "tool", "functions": "tool", "model": "opaque", "metadata": "opaque", "stream": "opaque",
		"temperature": "opaque", "top_p": "opaque", "max_tokens": "opaque", "max_completion_tokens": "opaque",
		"max_output_tokens": "opaque", "store": "opaque", "generationConfig": "opaque", "stop": "opaque",
	},
	"message": {
		"content": "content", "parts": "content", "tool_calls": "tool", "function_call": "tool",
		"reasoning_content": "text", "refusal": "text", "role": "opaque", "name": "opaque", "id": "opaque", "type": "opaque",
	},
	"content": {
		"content": "content", "text": "text", "thinking": "text", "arguments": "encoded", "input": "args",
		"args": "args", "output": "content", "result": "content", "functionCall": "tool", "functionResponse": "tool",
		"function_call": "tool", "function_response": "tool", "tool_calls": "tool", "summary": "content", "parts": "content",
		"type": "opaque", "id": "opaque", "name": "opaque", "role": "opaque", "thought": "opaque", "thoughtSignature": "opaque",
		"signature": "opaque", "source": "opaque", "inlineData": "opaque", "inline_data": "opaque", "fileData": "opaque",
		"image_url": "opaque", "url": "opaque", "data": "opaque", "binary": "opaque", "mimeType": "opaque", "mime_type": "opaque",
		"cache_control": "opaque", "tool_use_id": "opaque", "tool_call_id": "opaque", "call_id": "opaque", "index": "opaque",
		"is_error": "opaque", "error": "text",
	},
	"tool": {
		"function": "tool", "arguments": "encoded", "args": "args", "response": "args", "description": "text",
		"functionDeclarations": "tool", "function_declarations": "tool", "parameters": "args", "parametersJsonSchema": "args",
		"parameters_json_schema": "args", "type": "opaque", "name": "opaque", "id": "opaque", "index": "opaque",
		"call_id": "opaque", "tool_call_id": "opaque", "tool_use_id": "opaque", "id_field": "opaque", "strict": "opaque",
	},
}
var secretKey = map[string]bool{"password": true, "passwd": true, "pwd": true, "token": true, "api_key": true, "apikey": true, "secret": true, "access_token": true, "refresh_token": true}

func (p *plan) walk(doc *ojson.Doc, v ojson.Result, path, mode string, secret bool) bool {
	if v.IsArray() {
		i := 0
		for child := range v.Values() {
			childPath := path
			if mode != "root" && mode != "args" {
				childPath += "." + strconv.Itoa(i)
			}
			i++
			if !p.walk(doc, child, childPath, mode, secret) {
				return false
			}
		}
		return true
	}
	if mode == "opaque" {
		return true
	}
	if mode == "encoded" && v.Type == ojson.String {
		if !ojson.Valid(v.Str) {
			return false
		}
		obj := ojson.Parse(v.Str)
		if !obj.IsObject() || !valid(obj, 0) {
			return false
		}
		inner := ojson.NewDocString(v.Str)
		if !p.walk(inner, obj, "", "args", false) {
			return false
		}
		p.nested = append(p.nested, func() error { return doc.Set(path, inner.String()) })
		return true
	}
	if mode == "encoded" {
		mode = "args"
	}
	if v.IsObject() {
		open := mode == "args"
		for key, child := range v.All() {
			k := key.Str
			next, known := schema[mode][k]
			if open {
				next, known = "args", true
				if strings.Contains(strings.ToLower(k), "signature") {
					next = "opaque"
				}
			}
			if !known {
				return false
			}
			if k == "" || strings.ContainsAny(k, "\x00\n\r") {
				return false
			}
			target := ojson.Escape(k)
			if path != "" {
				target = path + "." + target
			}
			if !p.walk(doc, child, target, next, secret || (open && secretKey[strings.ToLower(k)])) {
				return false
			}
		}
		return true
	}
	if v.Type == ojson.Null {
		return true
	}
	if v.Type != ojson.String {
		return mode == "args" || mode == "opaque" || v.Type == ojson.True || v.Type == ojson.False || v.Type == ojson.Number
	}
	if mode != "content" && mode != "text" && mode != "args" && mode != "tool" {
		return false
	}
	if v.Str != "" {
		if len(p.fields) >= 2048 || doc.Get(path).Raw != v.Raw {
			return false
		}
		p.fields = append(p.fields, field{doc, path, secret})
		p.texts = append(p.texts, v.Str)
	}
	return true
}
