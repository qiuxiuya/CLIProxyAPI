package balance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Console's Go status reply, as opencode.ai/console/api/go/status answers
// a Go personal key: the meters in whole micro-cents, one US dollar 1e8.
const openCodeGoStatusReply = `{
  "subscriberUserId":"user_x","product":"go","termEndsAt":"2027-01-19T12:58:33.000Z",
  "useBalance":false,
  "access":{"startsAt":"2026-12-19T12:58:33.000Z","endsAt":"2027-01-19T12:58:33.000Z",
    "meters":{
      "fiveHour":{"limitMicroCents":"1200000000","usedMicroCents":"45918869"},
      "week":{"limitMicroCents":"3000000000","usedMicroCents":"937302028"},
      "month":{"limitMicroCents":"6000000000","usedMicroCents":"2795690012"}}}}`

// The Console's billing status for a workspace: prepaid with nothing left.
const openCodeBillingReply = `{"billingMode":"prepaid","mode":"pay-as-you-go","balanceMicroCents":"0",
  "creditLimitMicroCents":null,"availableMicroCents":"0","canPurchaseCredits":true,"canEnableAutoRecharge":true}`

func TestOpenCodeGoSourceAsksConsoleStatus(t *testing.T) {
	for _, base := range []string{
		"https://opencode.ai/inference/go/openai/v1",
		"https://opencode.ai/inference/go/anthropic",
		"https://opencode.ai/zen/go/v1",
	} {
		src, ok := sourceFor(Request{BaseURL: base})
		if !ok {
			t.Fatalf("%s: no balance source", base)
		}
		if src.URL != "https://opencode.ai/console/api/go/status" {
			t.Fatalf("%s: URL = %q", base, src.URL)
		}
		// the reply is read by its shape, so no reader of OpenCode's own
		if src.Read == nil || !src.KnownVendor || src.Split == nil {
			t.Fatalf("%s: source = %+v", base, src)
		}
	}
}

func TestOpenCodeZenSourceAsksBillingStatus(t *testing.T) {
	for _, base := range []string{
		"https://opencode.ai/zen/v1",
		"https://opencode.ai/inference/v1",
		"https://opencode.ai/inference/openai/v1",
	} {
		src, ok := sourceFor(Request{BaseURL: base})
		if !ok {
			t.Fatalf("%s: no balance source", base)
		}
		if src.URL != "https://opencode.ai/console/api/billing/status" {
			t.Fatalf("%s: URL = %q", base, src.URL)
		}
	}
}

func TestOpenCodeRepliesReadByShape(t *testing.T) {
	parts, ok := genericParts([]byte(openCodeGoStatusReply))
	if !ok {
		t.Fatal("Go status reply not read")
	}
	want := []struct{ label, text string }{{"5h", "$11.54"}, {"week", "$20.63"}, {"month", "$32.04"}}
	if len(parts) != len(want) {
		t.Fatalf("parts = %+v", parts)
	}
	for i, w := range want {
		if parts[i].Label != w.label || parts[i].Text != w.text {
			t.Errorf("part %d = %+v, want %s %s", i, parts[i], w.label, w.text)
		}
	}
	if got := JoinParts(parts); got != "5h $11.54 · week $20.63 · month $32.04" {
		t.Errorf("joined = %q", got)
	}

	// the billing status: what can be spent now; a workspace with credit
	// left, and an invoiced one with a credit limit
	for body, want := range map[string]string{
		openCodeBillingReply: "$0.00",
		`{"billingMode":"prepaid","balanceMicroCents":"1234500000","availableMicroCents":"1234500000"}`: "$12.35",
		`{"billingMode":"credit","balanceMicroCents":"0","availableMicroCents":"7500000000"}`:           "$75.00",
	} {
		got, errRead := readGeneric([]byte(body))
		if errRead != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", body, got, errRead, want)
		}
	}
}

func TestOpenCodeCustomGatewayIsNotOpenCodes(t *testing.T) {
	for _, base := range []string{
		"https://opencode.ai/inference/custom/acme/v1",
		"https://relay.example.com/v1",
		"https://opencode.ai/",
		"",
		"not a url",
	} {
		if src, ok := sourceFor(Request{BaseURL: base}); ok {
			t.Errorf("%q read as OpenCode's: %+v", base, src)
		}
	}
}

func TestOpenCodeBalanceRequestShape(t *testing.T) {
	var path, auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(openCodeGoStatusReply))
	}))
	defer server.Close()

	src, ok := sourceFor(Request{BaseURL: "https://opencode.ai/zen/go/v1", Key: "oc_sk_k"})
	if !ok {
		t.Fatal("no source for a Go base URL")
	}
	src.URL = server.URL + "/chat"
	result := (&Client{HTTP: server.Client()}).Read(context.Background(),
		Request{BaseURL: "https://opencode.ai/zen/go/v1", Key: "oc_sk_k"}, src)
	if !result.OK() || result.Text != "5h $11.54 · week $20.63 · month $32.04" {
		t.Fatalf("result = %+v", result)
	}
	if path != "/chat" || auth != "Bearer oc_sk_k" {
		t.Fatalf("asked %q with %q", path, auth)
	}
	if len(result.Parts) != 3 || !strings.HasPrefix(result.Parts[0].Text, "$") {
		t.Fatalf("parts = %+v", result.Parts)
	}
}
