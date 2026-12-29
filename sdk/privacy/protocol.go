package privacy

import (
	"strconv"
	"strings"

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
	// raw means the body cannot be walked as a structured payload. The guard
	// falls back to masking the request as plain text instead of rejecting it.
	raw bool
}

func (p *plan) finish() ([]byte, error) {
	for _, commit := range p.nested {
		if commit() != nil {
			return nil, ErrFormat
		}
	}
	return p.root.Bytes(), nil
}

// parse builds a masking plan for any JSON request. Unlike a schema validator
// it never rejects a request: unknown fields are scanned as text, invalid
// nested JSON or non-JSON bodies fall back to plain-text masking.
func parse(protocol string, body []byte) *plan {
	_ = protocol
	if len(body) == 0 || !ojson.ValidBytes(body) {
		return &plan{raw: true}
	}
	v := ojson.ParseBytes(body)
	if !v.IsObject() && !v.IsArray() {
		return &plan{raw: true}
	}
	p := &plan{root: ojson.NewDoc(body)}
	if !p.walk(p.root, v, "", "root", false) {
		return &plan{raw: true}
	}
	return p
}

// Context determines which strings are text, which fields are structural,
// and which are opaque transport or model metadata. Unknown keys default to
// text so newly introduced protocol fields are still masked.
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

// keptKeys are structural or opaque fields left as written wherever they
// appear, matching Magpie's JSON masking behavior.
var keptKeys = map[string]bool{
	"signature": true, "thoughtSignature": true, "thought_signature": true, "encrypted_content": true,
	"reasoning_opaque": true, "model": true, "id": true, "tool_use_id": true, "call_id": true, "item_id": true,
	"type": true, "role": true, "name": true, "namespace": true, "server_label": true, "server_name": true,
	"previous_response_id": true, "prompt_cache_key": true, "media_type": true, "mime_type": true, "mimeType": true,
	"url": true, "image_url": true, "file_id": true, "reasoning_effort": true, "effort": true,
	"stop_reason": true, "finish_reason": true, "status": true, "object": true, "event": true,
	"data": true, "source": true, "inlineData": true, "inline_data": true, "fileData": true,
	"cache_control": true, "index": true, "is_error": true, "strict": true,
}

var secretKey = map[string]bool{"password": true, "passwd": true, "pwd": true, "token": true, "api_key": true, "apikey": true, "secret": true, "access_token": true, "refresh_token": true}

func (p *plan) walk(doc *ojson.Doc, v ojson.Result, path, mode string, secret bool) bool {
	if v.IsArray() {
		i := 0
		for child := range v.Values() {
			childPath := path
			if childPath == "" {
				childPath = strconv.Itoa(i)
			} else {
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
		if v.Str != "" && ojson.Valid(v.Str) {
			obj := ojson.Parse(v.Str)
			if obj.IsObject() || obj.IsArray() {
				inner := ojson.NewDocString(v.Str)
				if p.walk(inner, obj, "", "args", false) {
					p.nested = append(p.nested, func() error { return doc.Set(path, inner.String()) })
					return true
				}
			}
		}
		// Invalid encoded JSON is masked as text instead of rejecting the request.
		mode = "text"
	} else if mode == "encoded" {
		mode = "args"
	}
	if v.IsObject() {
		open := mode == "args"
		for key, child := range v.All() {
			k := key.Str
			if k == "" || strings.ContainsAny(k, "\x00\n\r") {
				continue
			}
			var next string
			var known bool
			opaque := false
			if open {
				next = "args"
				if strings.Contains(strings.ToLower(k), "signature") {
					next, opaque = "opaque", true
				}
			} else if next, known = schema[mode][k]; known {
				opaque = next == "opaque"
			} else if keptKeys[k] {
				next, opaque = "opaque", true
			} else if child.Type == ojson.String {
				next = "text"
			} else {
				next = mode
			}
			target := ojson.Escape(k)
			if path != "" {
				target = path + "." + target
			}
			childSecret := secret
			if !opaque && secretKey[strings.ToLower(k)] {
				childSecret = true
			}
			if !p.walk(doc, child, target, next, childSecret) {
				return false
			}
		}
		return true
	}
	if v.Type == ojson.Null {
		return true
	}
	if v.Type != ojson.String {
		return true
	}
	if mode != "content" && mode != "text" && mode != "args" && mode != "tool" {
		mode = "text"
	}
	if v.Str != "" {
		if doc.Get(path).Raw != v.Raw {
			return false
		}
		p.fields = append(p.fields, field{doc, path, secret})
		p.texts = append(p.texts, v.Str)
	}
	return true
}
