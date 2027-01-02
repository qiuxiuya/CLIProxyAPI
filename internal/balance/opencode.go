package balance

import (
	"net/url"
	"strings"
)

// OpenCode's Console answers what a key's workspace has left at two paths its
// own pages call: Go's plan meters, and the prepaid balance. Both take the
// same key the inference gateway takes (an oc_sk_… personal key works), and
// neither is listed in the public API under /console/api/v2.
//
// Where to ask is OpenCode's to say; what the reply holds is read by its
// shape (generic.go), as for any other vendor: the meters of go/status, the
// balance amounts of billing/status.
const (
	openCodeConsoleGoStatus      = "/console/api/go/status"
	openCodeConsoleBillingStatus = "/console/api/billing/status"
)

// openCodeBalanceSource resolves a provider on OpenCode's gateway to the
// Console query that tells what it has left: Go's plan meters for a Go base
// URL (…/zen/go, …/inference/go), the workspace's prepaid balance for Zen's
// (…/zen, …/inference). A base URL elsewhere, and a user's own gateway under
// …/inference/custom, is not OpenCode's to read.
func openCodeBalanceSource(req Request) (Source, bool) {
	base := strings.TrimSpace(req.BaseURL)
	if base == "" {
		return Source{}, false
	}
	parsed, errParse := url.Parse(base)
	if errParse != nil || parsed.Host == "" || parsed.Scheme == "" {
		return Source{}, false
	}
	if !openCodeBalanceHost(parsed.Hostname()) {
		return Source{}, false
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if segments[0] != "zen" && segments[0] != "inference" {
		return Source{}, false
	}
	status := openCodeConsoleBillingStatus
	if len(segments) > 1 {
		switch segments[1] {
		case "go":
			status = openCodeConsoleGoStatus
		case "custom":
			return Source{}, false
		}
	}
	return genericSource(parsed.Scheme + "://" + parsed.Host + status), true
}

// openCodeBalanceHost reports whether host is OpenCode's: opencode.ai or any
// of its subdomains, as its gateway is also served at api.opencode.ai.
func openCodeBalanceHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "opencode.ai" || strings.HasSuffix(h, ".opencode.ai")
}
