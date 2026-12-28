package helps

import (
	"fmt"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	"github.com/tiktoken-go/tokenizer"
)

// CountOpenAIResponsesTokens approximates prompt tokens for standard OpenAI
// Responses API payloads, including instructions, input items, tools, and
// structured output format.
func CountOpenAIResponsesTokens(enc tokenizer.Codec, payload []byte) (int64, error) {
	if enc == nil {
		return 0, fmt.Errorf("encoder is nil")
	}
	if len(payload) == 0 {
		return 0, nil
	}

	root := util.ParseGJSONBytesNoCopy(payload)
	var segments []string
	addIfNotEmpty(&segments, root.Get("instructions").String())

	inputItems := root.Get("input")
	if inputItems.Type == ojson.String {
		addIfNotEmpty(&segments, inputItems.String())
	} else if inputItems.IsArray() {
		for _, item := range inputItems.Array() {
			itemType := item.Get("type").String()
			if itemType == "" && item.Get("role").String() != "" && item.Get("content").Exists() {
				itemType = "message"
			}
			addIfNotEmpty(&segments, item.Get("role").String())
			addIfNotEmpty(&segments, item.Get("name").String())
			switch itemType {
			case "message":
				collectResponsesContent(item.Get("content"), &segments)
			case "function_call":
				addIfNotEmpty(&segments, item.Get("name").String())
				addIfNotEmpty(&segments, item.Get("arguments").String())
			case "custom_tool_call":
				addIfNotEmpty(&segments, item.Get("name").String())
				addIfNotEmpty(&segments, item.Get("input").String())
			case "function_call_output", "custom_tool_call_output":
				collectResponsesContent(item.Get("output"), &segments)
			default:
				addIfNotEmpty(&segments, item.Get("text").String())
				addIfNotEmpty(&segments, item.Get("arguments").String())
				collectResponsesContent(item.Get("content"), &segments)
			}
		}
	}

	for _, tool := range root.Get("tools").Array() {
		addIfNotEmpty(&segments, tool.Get("type").String())
		addIfNotEmpty(&segments, tool.Get("name").String())
		addIfNotEmpty(&segments, tool.Get("description").String())
		if params := tool.Get("parameters"); params.Exists() {
			addIfNotEmpty(&segments, params.Raw)
		}
		if function := tool.Get("function"); function.Exists() {
			addIfNotEmpty(&segments, function.Get("name").String())
			addIfNotEmpty(&segments, function.Get("description").String())
			if params := function.Get("parameters"); params.Exists() {
				addIfNotEmpty(&segments, params.Raw)
			}
		}
	}

	if format := root.Get("text.format"); format.Exists() {
		addIfNotEmpty(&segments, format.Get("name").String())
		if schema := format.Get("schema"); schema.Exists() {
			val := schema.Raw
			if schema.Type == ojson.String {
				val = schema.String()
			}
			addIfNotEmpty(&segments, val)
		}
	}

	text := strings.Join(segments, "\n")
	if strings.TrimSpace(text) == "" {
		return 0, nil
	}
	count, err := enc.Count(text)
	if err != nil {
		return 0, err
	}
	return int64(count), nil
}

func collectResponsesContent(content ojson.Result, segments *[]string) {
	if !content.Exists() {
		return
	}
	if content.Type == ojson.String {
		addIfNotEmpty(segments, content.String())
		return
	}
	if content.IsArray() {
		for _, part := range content.Array() {
			addIfNotEmpty(segments, part.Get("type").String())
			addIfNotEmpty(segments, part.Get("text").String())
			addIfNotEmpty(segments, part.Get("refusal").String())
			addIfNotEmpty(segments, part.Get("image_url").String())
			addIfNotEmpty(segments, part.Get("audio").Raw)
		}
	}
}
