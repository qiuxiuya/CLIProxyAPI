package balance

import (
	"errors"
	"net/url"
	"strings"

	"github.com/MoeForge/moego/json"
)

// newAPIUserQuotaPath is the account quota inside new-api's key query, told to
// a key the relay lets ask it ("Allow querying user quota" on the key:
// data.user_quota), in new-api's units.
const (
	newAPIUserQuotaPath = "$data.user_quota.total_available / 500000"
	// newAPIUserSumPath is the account wallet plus its plan, where a relay
	// tells both to the key.
	newAPIUserSumPath = "($data.user_quota.total_available + $data.user_quota.subscription_available) / 500000"
	// newAPIUserSubPath is the plan alone, where the reply tells no wallet.
	newAPIUserSubPath = "$data.user_quota.subscription_available / 500000"
)

// errNewAPIUnlimitedKey is an unlimited new-api key whose relay does not let
// it read the account quota.
var errNewAPIUnlimitedKey = errors.New("this key has no quota of its own (unlimited), so the relay tells it no balance: turn on \"Allow querying user quota\" for the key on the relay's site, or give the account's access token and user ID")

// parseSuccessEnvelope decodes a relay's {"success":bool,"message":string}
// envelope, returning ok=false when the reply is not one.
func parseSuccessEnvelope(body []byte) (success bool, message string, ok bool) {
	var r struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Success == nil {
		return false, "", false
	}
	return *r.Success, r.Message, true
}

// newAPIKeyField picks the field to read from new-api's key query reply. A key
// with a quota of its own is told what is left of it (data.total_available).
// An unlimited key has none to tell, so the account's is read in its place
// when the relay tells it (data.user_quota), with its plan added where that is
// told too; otherwise the key is reported as telling no balance.
func newAPIKeyField(body []byte) (field string, accountWide bool, err error) {
	var r struct {
		Data struct {
			Unlimited bool `json:"unlimited_quota"`
			UserQuota *struct {
				Available    any `json:"total_available"`
				Subscription any `json:"subscription_available"`
			} `json:"user_quota"`
		} `json:"data"`
	}
	if errParse := json.Unmarshal(body, &r); errParse != nil || !r.Data.Unlimited {
		return newAPIKeyPath, false, nil
	}
	if q := r.Data.UserQuota; q != nil {
		_, wallet := asNumber(q.Available)
		_, plan := asNumber(q.Subscription)
		switch {
		case wallet && plan:
			return newAPIUserSumPath, true, nil
		case wallet:
			return newAPIUserQuotaPath, true, nil
		case plan:
			return newAPIUserSubPath, true, nil
		}
	}
	return "", false, errNewAPIUnlimitedKey
}

// keyNotToken drops a balance token that is only the provider's own key pasted
// there: the query is asked as with no token, the key as a Bearer the way a
// chat request sends it, not bare in Authorization as a new-api access token
// goes.
func keyNotToken(req Request) Request {
	token := strings.TrimSpace(req.BalanceToken)
	if len(token) > 7 && strings.EqualFold(token[:7], "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token != "" && token == strings.TrimSpace(req.Key) {
		req.BalanceToken = ""
	}
	return req
}

// accountQueryPairs relate a panel's account query to its query for a key,
// along with the field the account reply is read from.
var accountQueryPairs = []struct{ account, key, field string }{
	{sub2APIProfile, sub2APIKeyUsage, "$data.balance"},
	{newAPIUserSelf, newAPIKeyUsage, newAPIQuotaPath},
}

// keyQueryOf turns a request whose Balance URL is a panel's account query but
// which carries no token into the same panel's query for a key, since the
// account query can only be refused without a token. The saved URL is left as
// the user set it; a token pasted again asks the account query. A provider
// whose own headers carry an Authorization or Cookie is left as the user set
// it.
func keyQueryOf(req Request) Request {
	req = keyNotToken(req)
	if strings.TrimSpace(req.BalanceURL) == "" || strings.TrimSpace(req.BalanceToken) != "" {
		return req
	}
	for k, v := range req.Headers {
		if strings.TrimSpace(v) != "" && (strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Cookie")) {
			return req
		}
	}
	u, errParse := url.Parse(strings.TrimSpace(req.BalanceURL))
	if errParse != nil || u.Host == "" {
		return req
	}
	path := strings.TrimRight(u.Path, "/")
	for _, pair := range accountQueryPairs {
		base, ok := strings.CutSuffix(path, pair.account)
		if !ok {
			continue
		}
		u.Path, u.RawPath, u.RawQuery, u.Fragment = base+pair.key, "", "", ""
		req.BalanceURL = u.String()
		if strings.TrimSpace(req.BalancePath) == pair.field {
			req.BalancePath = ""
		}
		return req
	}
	return req
}

// userIDHeader moves a header whose name is a bare user id (a value typed into
// the header's name slot) into the New-Api-User header new-api's account query
// wants, when no such header is set yet.
func userIDHeader(headers map[string]string) map[string]string {
	var out map[string]string
	for k, v := range headers {
		if strings.TrimSpace(v) != "" || !allDigits(strings.TrimSpace(k)) {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(headers))
			for hk, hv := range headers {
				out[hk] = hv
			}
		}
		userID := strings.TrimSpace(k)
		delete(out, k)
		has := false
		for name, value := range out {
			if strings.EqualFold(name, newAPIUserHeader) && strings.TrimSpace(value) != "" {
				has = true
				break
			}
		}
		if has {
			continue
		}
		for name := range out {
			if strings.EqualFold(name, newAPIUserHeader) {
				delete(out, name)
			}
		}
		out[newAPIUserHeader] = userID
	}
	if out == nil {
		return headers
	}
	return out
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
