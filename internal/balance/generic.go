package balance

import (
	"slices"
	"strings"

	"github.com/MoeForge/moego/json"
)

// A reply of an endpoint this package knows nothing about is read by its
// shape: the meters it tells (a limit and what was used of it), else the
// names vendors commonly give what is left of a balance. That is what lets a
// vendor be read without code of its own: the endpoint is found by the probe
// (probe.go), and the amount by the shape read here.

// genericFieldNames are the field names a reply of unknown shape is read by,
// in the order they win when a reply carries several: the micro-cent amounts
// first (one US dollar is 1e8, as billing and Console APIs tell them), then
// the names vendors commonly give what is left of a balance. Each is looked
// for at any depth of the reply (genericFieldValue), so "usage.remaining" and
// "data.balance" are read alike.
var genericFieldNames = []string{
	"availableMicroCents",
	"balanceMicroCents",
	"remainingMicroCents",
	"creditBalanceMicroCents",
	"balance_usd",
	"available",
	"available_balance",
	"availableBalance",
	"remaining",
	"balance",
	"total_available",
	"totalBalance",
	"credits",
	"credit",
	"balanceMicrocents",
}

// genericFieldScales is what a field name is counted in, where it says so: a
// MicroCents amount is whole micro-cents of a US dollar.
func genericFieldScale(name string) float64 {
	if strings.Contains(strings.ToLower(name), "microcent") {
		return 1e8
	}
	return 1
}

// meterLimitKeys and meterUsedKeys are the names a limit and what was used of
// it go by, apart from the *limit / *used / *total / *spent suffixes any
// vendor prefixes with the model, window or pool they count.
var (
	meterLimitKeys = []string{"limit", "total", "quota", "max", "cap", "allowance", "allocation", "budget", "maximum"}
	meterUsedKeys  = []string{"used", "spent", "consumed", "usage", "consumed_units", "usage_units"}
)

// meterWindowNames names the windows vendors give meters of, as a card says
// them: a rolling five-hour window is "5h", whichever way its key spells it.
var meterWindowNames = map[string]string{
	"fivehour": "5h", "five_hour": "5h", "five_hours": "5h", "fiveday": "",
	"rolling": "5h", "rollingfivehour": "5h", "rolling_five_hour": "5h",
	"hourly": "hour", "hour": "hour",
	"day": "day", "daily": "day", "daily_pool": "day",
	"week": "week", "weekly": "week",
	"month": "month", "monthly": "month",
	"year": "year", "yearly": "year", "annual": "year",
}

// meterOrder is the order a card lists the known windows in: shortest first,
// as every vendor's own page does.
var meterOrder = []string{"5h", "hour", "day", "week", "month", "year"}

// readGeneric reads a reply whose shape this package knows nothing of: its
// meters when it tells any, else the first common name for what is left.
func readGeneric(body []byte) (string, error) {
	parts, ok := genericParts(body)
	if !ok {
		return "", errNoBalance
	}
	return JoinParts(parts), nil
}

// splitGeneric is a reply read by its shape, a row a meter (or the amount).
func splitGeneric(body []byte) []Part {
	parts, _ := genericParts(body)
	return parts
}

// genericFieldValue finds a number under a field name anywhere in the reply,
// "$" amounts first where the reply says which unit it is in.
func genericFieldValue(node any, name string) (float64, bool) {
	switch typed := node.(type) {
	case map[string]any:
		for key, child := range typed {
			if !strings.EqualFold(key, name) {
				continue
			}
			if number, ok := asNumber(child); ok {
				return number, true
			}
		}
		for _, child := range typed {
			if number, ok := genericFieldValue(child, name); ok {
				return number, true
			}
		}
	case []any:
		for _, child := range typed {
			if number, ok := genericFieldValue(child, name); ok {
				return number, true
			}
		}
	}
	return 0, false
}

// genericParts reads a reply of unknown shape: its meters when it tells any,
// else the first common name for what is left.
func genericParts(body []byte) ([]Part, bool) {
	if parts := genericMeterParts(body); len(parts) > 0 {
		return parts, true
	}
	var reply any
	if errUnmarshal := json.Unmarshal(body, &reply); errUnmarshal != nil {
		return nil, false
	}
	for _, name := range genericFieldNames {
		value, ok := genericFieldValue(reply, name)
		if !ok {
			continue
		}
		part := Part{Text: money("$", value/genericFieldScale(name))}
		return []Part{part}, true
	}
	return nil, false
}

// genericMeterParts reads every meter of the reply: an object telling a limit
// and what was used of it, under any two keys (limit/used, total/spent,
// limitMicroCents/usedMicroCents, …), with what is left of it as the amount.
// The key the object hangs under, when it names a window, labels the part.
func genericMeterParts(body []byte) []Part {
	var reply any
	if errUnmarshal := json.Unmarshal(body, &reply); errUnmarshal != nil {
		return nil
	}
	var out []Part
	collectMeterParts(reply, "", &out)
	if len(out) == 0 {
		return nil
	}
	slices.SortStableFunc(out, meterPartOrder)
	return out
}

// collectMeterParts walks the reply for meter objects. A meter is an object
// with one numeric limit and one numeric used figure of the same unit; the
// map key it hangs under labels it.
func collectMeterParts(node any, label string, out *[]Part) {
	switch typed := node.(type) {
	case map[string]any:
		if part, ok := meterPart(typed, label); ok {
			*out = append(*out, part)
		}
		for key, child := range typed {
			collectMeterParts(child, key, out)
		}
	case []any:
		for _, child := range typed {
			collectMeterParts(child, label, out)
		}
	}
}

// meterKeyOf normalizes a meter key: lowercased, and a *MicroCents suffix
// dropped with the scale it tells (1e8 to the dollar).
func meterKeyOf(key string) (base string, scale float64) {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, suffix := range []string{"microcents", "_micro_cents", "_microcents"} {
		if trimmed, ok := strings.CutSuffix(k, suffix); ok {
			return trimmed, 1e8
		}
	}
	return k, 1
}

// meterKeyKind says whether a normalized key names a limit, a used figure, or
// neither.
func meterKeyKind(base string) string {
	switch {
	case slices.Contains(meterLimitKeys, base):
		return "limit"
	case slices.Contains(meterUsedKeys, base):
		return "used"
	case strings.HasSuffix(base, "limit"), strings.HasSuffix(base, "total"), strings.HasSuffix(base, "maximum"):
		return "limit"
	case strings.HasSuffix(base, "used"), strings.HasSuffix(base, "spent"):
		return "used"
	}
	return ""
}

// meterPart reads one object as a meter: what is left of its limit.
func meterPart(obj map[string]any, label string) (Part, bool) {
	var limit, used float64
	var limitScale, usedScale float64
	haveLimit, haveUsed := false, false
	for key, value := range obj {
		base, scale := meterKeyOf(key)
		number, okNumber := asNumber(value)
		if !okNumber {
			continue
		}
		switch meterKeyKind(base) {
		case "limit":
			if haveLimit {
				continue // two limits: not one meter
			}
			limit, limitScale, haveLimit = number, scale, true
		case "used":
			if haveUsed {
				continue
			}
			used, usedScale, haveUsed = number, scale, true
		}
	}
	if !haveLimit || !haveUsed || limitScale != usedScale {
		return Part{}, false
	}
	left := limit - used
	if left < 0 {
		left = 0
	}
	part := Part{Label: meterWindowName(label)}
	if limitScale > 1 {
		// told in micro-cents: dollars
		part.Text = money("$", left/limitScale)
		part.Total = money("$", limit/limitScale)
	} else {
		part.Text = money("", left)
		part.Total = money("", limit)
	}
	if limit > 0 {
		share := used / limit * 100
		if share > 100 {
			share = 100
		}
		if share < 0 {
			share = 0
		}
		part.Percent = &share
	}
	return part, true
}

// meterWindowName names a meter's window as a card says it: "5h", "week",
// "month", else the key as the vendor spells it.
func meterWindowName(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if name, ok := meterWindowNames[k]; ok {
		return name
	}
	return strings.TrimSpace(key)
}

// meterPartOrder lists a reply's meters shortest window first, then by name.
func meterPartOrder(a, b Part) int {
	rank := func(label string) int {
		if i := slices.Index(meterOrder, label); i >= 0 {
			return i
		}
		return len(meterOrder)
	}
	if ra, rb := rank(a.Label), rank(b.Label); ra != rb {
		return ra - rb
	}
	return strings.Compare(a.Label, b.Label)
}
