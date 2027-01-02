package balance

import (
	"context"
	"errors"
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

// newAPIUserHeader is where a new-api relay's /api/user/self wants the user id
// beside its access token.
const newAPIUserHeader = "New-Api-User"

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
	// AccountWide marks an amount that is the account's rather than this
	// key's own (e.g. new-api's user_quota for an unlimited key).
	AccountWide bool `json:"account_wide,omitempty"`
}

// OK reports whether the read produced a displayable amount.
func (r Result) OK() bool { return r.Error == "" && r.Text != "" }

// Read fetches and parses the balance described by src for req.
func (c *Client) Read(ctx context.Context, req Request, src Source) Result {
	if c == nil {
		c = DefaultClient()
	}
	method, errMethod := balanceMethodOf(src.Method)
	if errMethod != nil {
		return Result{Error: errMethod.Error()}
	}
	// An account query without its token asks the same panel's key query
	// instead (keyQueryOf); a header whose name is a bare user id becomes
	// New-Api-User for a new-api account query.
	req = keyQueryOf(req)
	req.Headers = userIDHeader(req.Headers)
	token := src.Token
	if token == "" {
		token = strings.TrimSpace(req.BalanceToken)
	}

	var body []byte
	var status int
	var err error
	requestURL := src.URL
	if !src.KnownVendor {
		requestURL = expandKeyURL(requestURL, req.Key)
	}
	body, status, err = c.ask(ctx, requestURL, req.Key, req.Headers, method, token)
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
	accountWide := false
	if field == "" {
		field = defaultFieldForURL(src.URL)
	}
	// A Balance URL the user named with no Balance Path, and an endpoint
	// whose reply has no default field: read by the reply's shape.
	if field == "" {
		text, errGeneric := readGeneric(body)
		if errGeneric != nil {
			return Result{Error: errGeneric.Error(), Status: status}
		}
		return Result{Text: text, Parts: splitGeneric(body), Status: status}
	}
	// new-api's key query: an unlimited key has no quota of its own, so read
	// the account's quota where the relay tells it.
	if field == newAPIKeyPath && urlPath(src.URL) == newAPIKeyUsage && strings.TrimSpace(req.BalancePath) == "" {
		if chosen, wide, errField := newAPIKeyField(body); errField != nil {
			return Result{Error: errField.Error(), Status: status}
		} else {
			field, accountWide = chosen, wide
		}
	}
	parts, errParts := ReadPath(body, field)
	if errParts != nil {
		return Result{Error: errParts.Error(), Status: status}
	}
	return Result{Text: JoinParts(parts), Parts: parts, Status: status, AccountWide: accountWide}
}

// keyPlaceholders matches the placeholders a Balance URL or header may use for
// the API key: {key}, {apiKey}, {api_key}, {token} and their braced forms.
var keyPlaceholders = []string{
	"{{api_key}}", "{{API_KEY}}", "{{apiKey}}", "{{token}}",
	"{{key}}", "{api_key}", "{API_KEY}", "{apiKey}", "{token}", "{key}",
	"${api_key}", "${API_KEY}", "${apiKey}", "${token}", "${key}",
}

// expandKeyURL replaces any key placeholder in a URL with the escaped key.
func expandKeyURL(raw, key string) string {
	return replaceKeyPlaceholders(strings.TrimSpace(raw), key, true)
}

// replaceKeyPlaceholders substitutes the key for every placeholder name in s,
// escaped for a URL query when inURL is true. Both URLs and header values use
// the same names, as a vendor may ask the key in either place.
func replaceKeyPlaceholders(s, key string, inURL bool) string {
	if key == "" || s == "" {
		return s
	}
	replacement := key
	if inURL {
		replacement = url.QueryEscape(key)
	}
	out := s
	for _, placeholder := range keyPlaceholders {
		if strings.Contains(out, placeholder) {
			out = strings.ReplaceAll(out, placeholder, replacement)
		}
	}
	return out
}

// balanceMethodOf validates a configured balance request method: only GET
// (the default) and POST are accepted.
func balanceMethodOf(method string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", http.MethodGet:
		return http.MethodGet, nil
	case http.MethodPost:
		return http.MethodPost, nil
	}
	return "", fmt.Errorf("the balance method %q is neither GET nor POST", method)
}

// balanceAuthorization is the Authorization value for an account-level token:
// a JWT (eyJ… with two dots) is sent as a Bearer, while a new-api access token
// goes bare, as its panel expects.
func balanceAuthorization(token string) string {
	token = strings.TrimSpace(token)
	if strings.Contains(token, " ") {
		return token
	}
	if strings.HasPrefix(token, "eyJ") && strings.Count(token, ".") == 2 {
		return "Bearer " + token
	}
	return token
}

// ask performs one balance HTTP request, returning the body and the upstream
// status. A refusal carried in the reply ({"success":false,"message":…}) is
// returned as an error even on HTTP 200, as a relay reports it.
func (c *Client) ask(ctx context.Context, rawURL, key string, headers map[string]string, method, token string) ([]byte, int, error) {
	if errWait := balanceReadLimits.wait(ctx, rawURL); errWait != nil {
		return nil, 0, errWait
	}
	req, errReq := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if errReq != nil {
		return nil, 0, errReq
	}
	for k, v := range headers {
		req.Header.Set(k, replaceKeyPlaceholders(v, key, false))
	}
	switch {
	case token != "":
		req.Header.Set("Authorization", balanceAuthorization(token))
	case key != "" && req.Header.Get("Authorization") == "":
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Accept", "application/json")

	client := c.HTTP
	if client == nil {
		client = DefaultClient().HTTP
	}
	resp, errDo := client.Do(req)
	if errDo != nil {
		return nil, 0, maskKeyInError(errDo, key)
	}
	balanceReadLimits.observe(rawURL, resp)
	defer func() {
		_ = resp.Body.Close()
	}()
	body, errRead := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if errRead != nil {
		return nil, resp.StatusCode, errRead
	}
	if msg, refused := balanceRefusal(body); refused {
		msg = newAPIUserHint(msg)
		if resp.StatusCode >= 300 {
			return body, resp.StatusCode, errors.New(resp.Status + ": " + msg)
		}
		return body, resp.StatusCode, errors.New(msg)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Show a JSON error body on one line; an HTML error page says nothing.
		msg := strings.Join(strings.Fields(string(body)), " ")
		switch {
		case msg == "":
			return body, resp.StatusCode, fmt.Errorf("balance endpoint returned status %d", resp.StatusCode)
		case !strings.HasPrefix(msg, "{"):
			return body, resp.StatusCode, fmt.Errorf("balance endpoint returned status %d", resp.StatusCode)
		default:
			if r := []rune(msg); len(r) > 200 {
				msg = string(r[:200]) + "…"
			}
			return body, resp.StatusCode, fmt.Errorf("balance endpoint returned status %d: %s", resp.StatusCode, msg)
		}
	}
	return body, resp.StatusCode, nil
}

// maskKeyInError replaces the key in a transport error (a URL it names carries
// the key in its query) so it is never shown on a card.
func maskKeyInError(err error, key string) error {
	if err == nil || key == "" {
		return err
	}
	escaped := url.QueryEscape(key)
	if escaped != "" && strings.Contains(err.Error(), escaped) {
		return errors.New(strings.ReplaceAll(err.Error(), escaped, "***"))
	}
	if strings.Contains(err.Error(), key) {
		return errors.New(strings.ReplaceAll(err.Error(), key, "***"))
	}
	return err
}

// balanceRefusal reads a relay's refusal envelope {"success":false,"message":…},
// which new-api answers with both 401 and 200. A reply without the two is not
// one.
func balanceRefusal(body []byte) (string, bool) {
	success, message, ok := parseSuccessEnvelope(body)
	if !ok || success {
		return "", false
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return "", false
	}
	return message, true
}

// newAPIUserHint prefixes an actionable hint to a new-api refusal about the
// New-Api-User header, leaving any other message as it came.
func newAPIUserHint(msg string) string {
	if !strings.Contains(strings.ToLower(msg), strings.ToLower(newAPIUserHeader)) {
		return msg
	}
	return "fill in your user ID (shown in the site's personal settings) beside the provider's account balance token, as the New-Api-User header; the relay said: " + msg
}
