package balance

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/json"
)

// Source describes where a provider's balance is asked and how its reply
// reads. It mirrors magpie's balanceSource without the wallet/credit extras.
type Source struct {
	URL    string
	Method string
	Token  string
	Read   func(body []byte) (string, error)
	Split  func(body []byte) []Part
	Field  string
	// KnownVendor marks a source whose reply shape this package understands,
	// so the results are safe to cache and display without a user Balance Path.
	KnownVendor bool
}

// request describes one configured OpenAI-compatible provider as far as the
// balance read is concerned.
type Request struct {
	BaseURL       string
	Name          string
	Key           string
	Headers       map[string]string
	BalanceURL    string
	BalancePath   string
	BalanceMethod string
	BalanceToken  string
	ProxyURL      string
}

// knownVendorHosts maps a base URL host to the balance endpoint and reader
// the vendor answers on. Only hosts with a documented, stable endpoint are
// listed; custom relays are handled by Probe instead.
func sourceFor(req Request) (Source, bool) {
	if strings.TrimSpace(req.BalanceURL) != "" {
		path := strings.TrimSpace(req.BalancePath)
		src := Source{
			URL:    strings.TrimSpace(req.BalanceURL),
			Method: normalizeMethod(req.BalanceMethod),
			Token:  strings.TrimSpace(req.BalanceToken),
		}
		// sub2api's key usage reply needs its unit read for the currency sign,
		// so a provider naming that URL without a field of its own is read by
		// the dedicated reader rather than a bare "$remaining" path.
		if path == "" && urlPath(src.URL) == sub2APIKeyUsage {
			src.Read = readSub2APIUsage
			src.KnownVendor = true
			return src, true
		}
		if path == "" {
			path = defaultFieldForURL(src.URL)
		}
		src.Field = path
		return src, true
	}

	// OpenCode's Console tells a key's workspace what it has left: a Go
	// plan's meters, or Zen's prepaid balance. Asked before the host
	// switch because the same host serves both gateways (/zen/go and /zen,
	// or /inference/go and /inference).
	if src, ok := openCodeBalanceSource(req); ok {
		return src, true
	}

	host := hostOf(req.BaseURL)
	switch host {
	case "api.deepseek.com":
		return Source{
			URL:         "https://api.deepseek.com/user/balance",
			KnownVendor: true,
			Read:        readDeepSeek,
			Split:       readDeepSeekSplit,
		}, true
	case "api.moonshot.cn":
		return Source{URL: "https://api.moonshot.cn/v1/users/me/balance", KnownVendor: true, Read: readMoonshot("¥")}, true
	case "api.moonshot.ai":
		return Source{URL: "https://api.moonshot.ai/v1/users/me/balance", KnownVendor: true, Read: readMoonshot("$")}, true
	case "openrouter.ai":
		return Source{URL: openRouterCreditsURL, KnownVendor: true, Read: readOpenRouter}, true
	case "ai-gateway.vercel.sh":
		return Source{URL: "https://ai-gateway.vercel.sh/v1/credits", KnownVendor: true, Read: readVercelCredits}, true
	case "api.stepfun.com":
		return Source{URL: "https://api.stepfun.com/v1/accounts", KnownVendor: true, Read: readStepFun("¥")}, true
	case "api.stepfun.ai":
		return Source{URL: "https://api.stepfun.ai/v1/accounts", KnownVendor: true, Read: readStepFun("$")}, true
	case "api.xiaomimimo.com":
		return Source{URL: "https://api.xiaomimimo.com/v1/platform/balance", KnownVendor: true, Read: readXiaomiBalance}, true
	case "api.siliconflow.cn":
		return Source{URL: "https://api.siliconflow.cn/v1/user/info", KnownVendor: true, Read: readSiliconFlow("¥")}, true
	case "api.siliconflow.com":
		return Source{URL: "https://api.siliconflow.com/v1/user/info", KnownVendor: true, Read: readSiliconFlow("$")}, true
	case "aihubmix.com":
		return Source{URL: "https://aihubmix.com/dashboard/billing/remain", KnownVendor: true, Read: readAiHubMix}, true
	case "modelscope.cn", "api-inference.modelscope.cn":
		return Source{URL: modelScopeBalanceURL, KnownVendor: true, Read: readModelScope}, true
	case "ollama.com":
		return Source{URL: "https://ollama.com/api/usage", KnownVendor: true, Read: readOllamaCredits}, true
	}
	return Source{}, false
}

// knownVendorSource reports whether the request's base URL host maps to a
// known vendor balance endpoint (rather than needing an explicit Balance URL
// or a probe).
func knownVendorSource(req Request) (Source, bool) {
	if strings.TrimSpace(req.BalanceURL) != "" || strings.TrimSpace(req.BaseURL) == "" {
		return Source{}, false
	}
	src, ok := sourceFor(req)
	if !ok {
		return Source{}, false
	}
	return src, src.KnownVendor
}

// defaultFieldForURL picks the path that reads an amount from a well-known
// balance endpoint the user named without an explicit Balance Path.
func defaultFieldForURL(raw string) string {
	path := urlPath(raw)
	switch path {
	case "/api/usage/token":
		return newAPIKeyPath
	case "/api/user/self":
		return newAPIQuotaPath
	case sub2APIProfile:
		return "$data.balance"
	case sub2APIKeyUsage:
		return "$remaining"
	case "/dashboard/billing/credit_grants":
		return "$total_available"
	}
	return ""
}

var errNoBalance = errors.New("no balance in the reply")

// readDeepSeek reads DeepSeek's account balance, one entry per currency.
func readDeepSeek(body []byte) (string, error) {
	amounts, err := deepSeekAmounts(body)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(amounts))
	for i, a := range amounts {
		parts[i] = money(currencySign(a.code), a.total)
	}
	return strings.Join(parts, " · "), nil
}

func readDeepSeekSplit(body []byte) []Part {
	amounts, err := deepSeekAmounts(body)
	if err != nil {
		return nil
	}
	var out []Part
	for _, a := range amounts {
		if !a.split || a.granted == 0 {
			continue
		}
		sign := currencySign(a.code)
		out = append(out,
			Part{Label: "Granted", Text: money(sign, a.granted)},
			Part{Label: "Topped up", Text: money(sign, a.topped)},
		)
	}
	return out
}

type deepSeekAmount struct {
	code                   string
	total, granted, topped float64
	split                  bool
}

func deepSeekAmounts(body []byte) ([]deepSeekAmount, error) {
	var r struct {
		Infos []struct {
			Currency string `json:"currency"`
			Total    any    `json:"total_balance"`
			Granted  any    `json:"granted_balance"`
			Topped   any    `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	var amounts []deepSeekAmount
	for _, info := range r.Infos {
		total, ok := asNumber(info.Total)
		if !ok {
			continue
		}
		amount := deepSeekAmount{code: strings.ToUpper(info.Currency), total: total}
		granted, grantedOK := asNumber(info.Granted)
		topped, toppedOK := asNumber(info.Topped)
		if grantedOK && toppedOK {
			amount.granted, amount.topped, amount.split = granted, topped, true
		}
		amounts = append(amounts, amount)
	}
	if len(amounts) == 0 {
		return nil, errNoBalance
	}
	// DeepSeek lists currencies in an unstable order; sort a currency with
	// money left first, then by code, so the primary amount never swaps.
	sort.SliceStable(amounts, func(i, j int) bool {
		if (amounts[i].total > 0) != (amounts[j].total > 0) {
			return amounts[i].total > 0
		}
		return amounts[i].code < amounts[j].code
	})
	return amounts, nil
}

func readMoonshot(sign string) func([]byte) (string, error) {
	return func(body []byte) (string, error) {
		var r struct {
			Data struct {
				Available any `json:"available_balance"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return "", err
		}
		v, ok := asNumber(r.Data.Available)
		if !ok {
			return "", errNoBalance
		}
		return money(sign, v), nil
	}
}

// readSub2APIUsage reads a sub2api key usage reply:
//
//	{"mode":"unrestricted","remaining":299.72449908,"balance":299.72449908,"unit":"USD"}
//
// remaining is what the key can spend (its own quota, or its wallet/plan);
// balance is the account's wallet. A quota_limited key carries quota.remaining
// instead and may have no remaining at all.
func readSub2APIUsage(body []byte) (string, error) {
	var r struct {
		Remaining any    `json:"remaining"`
		Balance   any    `json:"balance"`
		Unit      string `json:"unit"`
		Quota     *struct {
			Remaining any `json:"remaining"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	sign := currencySign(r.Unit)
	if sign == "" {
		sign = "$"
	}
	for _, candidate := range []any{r.Remaining, r.Balance} {
		if v, ok := asNumber(candidate); ok {
			return money(sign, v), nil
		}
	}
	if r.Quota != nil {
		if v, ok := asNumber(r.Quota.Remaining); ok {
			return money(sign, v), nil
		}
	}
	return "", errNoBalance
}

const openRouterCreditsURL = "https://openrouter.ai/api/v1/credits"

func readOpenRouter(body []byte) (string, error) {
	var r struct {
		Data struct {
			Credits any `json:"total_credits"`
			Usage   any `json:"total_usage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	credits, ok := asNumber(r.Data.Credits)
	if !ok {
		return "", errNoBalance
	}
	used, _ := asNumber(r.Data.Usage)
	return money("$", credits-used), nil
}

func readVercelCredits(body []byte) (string, error) {
	var r struct {
		Balance any `json:"balance"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	v, ok := asNumber(r.Balance)
	if !ok {
		return "", errNoBalance
	}
	return money("$", v), nil
}

func readStepFun(sign string) func([]byte) (string, error) {
	return func(body []byte) (string, error) {
		var r struct {
			Balance any `json:"balance"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return "", err
		}
		v, ok := asNumber(r.Balance)
		if !ok {
			return "", errNoBalance
		}
		return money(sign, v), nil
	}
}

func readXiaomiBalance(body []byte) (string, error) {
	var r struct {
		Infos []struct {
			Currency string `json:"currency"`
			Total    any    `json:"total_available"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	parts := make([]string, 0, len(r.Infos))
	for _, info := range r.Infos {
		total, ok := asNumber(info.Total)
		if !ok {
			continue
		}
		parts = append(parts, money(currencySign(info.Currency), total))
	}
	if len(parts) == 0 {
		return "", errNoBalance
	}
	return strings.Join(parts, " · "), nil
}

func readSiliconFlow(sign string) func([]byte) (string, error) {
	return func(body []byte) (string, error) {
		var r struct {
			Data struct {
				Total any `json:"totalBalance"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return "", err
		}
		v, ok := asNumber(r.Data.Total)
		if !ok {
			return "", errNoBalance
		}
		return money(sign, v), nil
	}
}

func readAiHubMix(body []byte) (string, error) {
	var r struct {
		Remain any `json:"total_usage"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	v, ok := asNumber(r.Remain)
	if !ok {
		return "", errNoBalance
	}
	if v < 0 || v == 100_000_000 {
		return "", errors.New("this key has no limit: add the account's management key to see its balance")
	}
	return money("$", v), nil
}

const modelScopeBalanceURL = "https://modelscope.cn/openapi/v1/magicubes/balance"

func readModelScope(body []byte) (string, error) {
	var r struct {
		Data struct {
			Available any `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	v, ok := asNumber(r.Data.Available)
	if !ok {
		return "", errNoBalance
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + " 魔粒", nil
}

func readOllamaCredits(body []byte) (string, error) {
	var r struct {
		Credits any `json:"credits"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	v, ok := asNumber(r.Credits)
	if !ok {
		return "", errNoBalance
	}
	return money("$", v), nil
}

func money(sign string, v float64) string {
	return sign + strconv.FormatFloat(v, 'f', 2, 64)
}

func currencySign(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "CNY", "RMB":
		return "¥"
	case "USD":
		return "$"
	case "":
		return ""
	}
	return strings.ToUpper(code) + " "
}

func hostOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func urlPath(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimRight(parsed.Path, "/")
}

func normalizeMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "POST":
		return "POST"
	case "GET", "":
		return "GET"
	}
	return "GET"
}

// FormatMethod reports whether the given method name is valid.
func FormatMethod(method string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", "GET":
		return "GET", nil
	case "POST":
		return "POST", nil
	}
	return "", fmt.Errorf("the balance method %q is neither GET nor POST", method)
}
