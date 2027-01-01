package balance

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/proxyutil"
)

// maxBodyBytes bounds a balance reply read into memory.
const maxBodyBytes = 1 << 20

// Client performs the balance HTTP requests, applying a bounded timeout only
// while acquiring the balance response.
type Client struct {
	HTTP *http.Client
}

// DefaultClient returns a Client with a default timeout and no proxy.
func DefaultClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// NewClient builds a Client optionally routed through proxyURL.
func NewClient(proxyURL string) *Client {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return DefaultClient()
	}
	transport, _, errBuild := proxyutil.BuildHTTPTransport(proxyURL)
	if errBuild != nil || transport == nil {
		return DefaultClient()
	}
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second, Transport: transport}}
}

// Result is the outcome of reading one balance source.
type Result struct {
	// Text is the joined amounts, empty when unavailable.
	Text string `json:"text,omitempty"`
	// Parts are the individual labeled amounts, when the source produced them.
	Parts []Part `json:"parts,omitempty"`
	// Error explains a failed read, empty on success.
	Error string `json:"error,omitempty"`
	// Status is the upstream HTTP status, 0 when the read never reached it.
	Status int `json:"status,omitempty"`
}

// OK reports whether the read produced a displayable amount.
func (r Result) OK() bool { return r.Error == "" && r.Text != "" }

// Read fetches and parses the balance described by src for req.
func (c *Client) Read(ctx context.Context, req Request, src Source) Result {
	if c == nil {
		c = DefaultClient()
	}
	method := src.Method
	if method == "" {
		method = "GET"
	}
	token := src.Token
	if token == "" {
		token = strings.TrimSpace(req.BalanceToken)
	}

	var body []byte
	var status int
	var err error
	if src.KnownVendor && src.URL != "" {
		body, status, err = c.get(ctx, src.URL, req.Key, req.Headers, nil)
	} else {
		body, status, err = c.get(ctx, expandKeyURL(src.URL, req.Key), req.Key, req.Headers, &balanceCall{
			method: method,
			token:  token,
		})
	}
	if err != nil {
		return Result{Error: err.Error(), Status: status}
	}

	if src.Read != nil {
		text, errRead := src.Read(body)
		if errRead != nil {
			return Result{Error: errRead.Error(), Status: status}
		}
		result := Result{Text: text, Status: status}
		if src.Split != nil {
			result.Parts = src.Split(body)
		}
		return result
	}

	field := src.Field
	if field == "" {
		field = defaultFieldForURL(src.URL)
	}
	parts, errParts := ReadPath(body, field)
	if errParts != nil {
		return Result{Error: errParts.Error(), Status: status}
	}
	return Result{Text: JoinParts(parts), Parts: parts, Status: status}
}

type balanceCall struct {
	method string
	token  string
}

// keyPlaceholder matches the placeholders a Balance URL or header may use for
// the API key: {key}, {apiKey}, {api_key}, {token} and their braced forms.
var keyPlaceholders = []string{
	"{{api_key}}", "{{API_KEY}}", "{{apiKey}}", "{{token}}",
	"{{key}}", "{api_key}", "{API_KEY}", "{apiKey}", "{token}", "{key}",
	"${api_key}", "${API_KEY}", "${apiKey}", "${token}", "${key}",
}

// expandKeyURL replaces any key placeholder in a URL with the escaped key.
func expandKeyURL(raw, key string) string {
	out := strings.TrimSpace(raw)
	for _, placeholder := range keyPlaceholders {
		if strings.Contains(out, placeholder) {
			out = strings.ReplaceAll(out, placeholder, url.QueryEscape(key))
		}
	}
	return out
}

// get issues a GET request for a balance endpoint, returning the body and
// the upstream status.
func (c *Client) get(ctx context.Context, rawURL, key string, headers map[string]string, call *balanceCall) ([]byte, int, error) {
	req, errReq := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if errReq != nil {
		return nil, 0, errReq
	}
	for k, v := range headers {
		req.Header.Set(k, strings.ReplaceAll(v, "$TOKEN$", key))
	}
	if call != nil && call.token != "" {
		req.Header.Set("Authorization", "Bearer "+call.token)
	} else if key != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Accept", "application/json")

	client := c.HTTP
	if client == nil {
		client = DefaultClient().HTTP
	}
	resp, errDo := client.Do(req)
	if errDo != nil {
		return nil, 0, errDo
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	body, errRead := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if errRead != nil {
		return nil, resp.StatusCode, errRead
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return body, resp.StatusCode, fmt.Errorf("balance endpoint returned status %d", resp.StatusCode)
	}
	return body, resp.StatusCode, nil
}
