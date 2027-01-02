package balance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenericFieldPathsReadCommonNames(t *testing.T) {
	for body, want := range map[string]string{
		`{"balance":12.5}`:                       "$12.50",
		`{"data":{"balance":7}}`:                 "$7.00",
		`{"data":{"total_available":1500000}}`:   "$1500000.00",
		`{"available_balance":"3.25"}`:           "$3.25",
		`{"credits":40}`:                         "$40.00",
		`{"balanceMicroCents":"1234500000"}`:     "$12.35",
		`{"availableMicroCents":"5000000000"}`:   "$50.00",
		`{"data":{"remaining":"9.99"}}`:          "$9.99",
		`{"data":{"available_balance":"1.5"}}`:   "$1.50",
		`{"data":{"total_available":"2500000"}}`: "$2500000.00",
		`{"data":{"credits":18}}`:                "$18.00",
	} {
		got, errRead := readGeneric([]byte(body))
		if errRead != nil {
			t.Errorf("%s: %v", body, errRead)
			continue
		}
		if got != want {
			t.Errorf("%s = %q, want %q", body, got, want)
		}
	}
}

func TestGenericReadsMeters(t *testing.T) {
	// a Go-style meters reply, as OpenCode's Console tells it
	body := []byte(`{"product":"go","access":{"meters":{
		"fiveHour":{"limitMicroCents":"1200000000","usedMicroCents":"45918869"},
		"week":{"limitMicroCents":"3000000000","usedMicroCents":"937302028"},
		"month":{"limitMicroCents":"6000000000","usedMicroCents":"2795690012"}}}}`)
	parts, ok := genericParts(body)
	if !ok || len(parts) != 3 {
		t.Fatalf("parts = %+v ok=%v", parts, ok)
	}
	want := []struct{ label, text, total string }{
		{"5h", "$11.54", "$12.00"},
		{"week", "$20.63", "$30.00"},
		{"month", "$32.04", "$60.00"},
	}
	for i, w := range want {
		if parts[i].Label != w.label || parts[i].Text != w.text || parts[i].Total != w.total {
			t.Errorf("part %d = %+v, want %s %s/%s", i, parts[i], w.label, w.text, w.total)
		}
		if parts[i].Percent == nil {
			t.Errorf("part %d: no share used", i)
		}
	}
	// limit and used under other names, in plain units
	other := []byte(`{"quota":{"total":1000,"spent":250},"daily":{"limit":50,"used":10}}`)
	parts, ok = genericParts(other)
	if !ok || len(parts) != 2 {
		t.Fatalf("other = %+v ok=%v", parts, ok)
	}
	if parts[0].Label != "day" || parts[0].Text != "40.00" || parts[1].Label != "quota" || parts[1].Text != "750.00" {
		t.Errorf("other parts = %+v", parts)
	}
}

func TestGenericDoesNotReadUnrelatedReplies(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"success":true,"data":{}}`,
		`{"error":{"message":"nope"}}`,
		`{"limitMicroCents":"100000000"}`, // a limit with nothing used of it
		`not json`,
	} {
		if _, errRead := readGeneric([]byte(body)); errRead == nil {
			t.Errorf("%s read as a balance", body)
		}
	}
}

func TestProbeFindsAndReadsGenericEndpoint(t *testing.T) {
	enableLocalProbe(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			_, _ = w.Write([]byte(`{"usage":{"remaining":42.5,"unit":"USD"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result := ProbeBalance(context.Background(), server.URL+"/v1", "sk-test", nil, &Client{HTTP: server.Client()})
	if !result.Found || result.URL != server.URL+"/usage" || !result.Generic {
		t.Fatalf("probe = %+v", result)
	}
	res := Get(context.Background(), Request{Name: "relay", BaseURL: server.URL + "/v1", Key: "sk-test"}, "")
	if !res.OK() || res.Text != "$42.50" {
		t.Fatalf("get = %+v", res)
	}
	if res.Source != "probe" || res.BalanceURL != server.URL+"/usage" {
		t.Errorf("source = %+v", res)
	}
}

func TestConfiguredBalanceURLWithoutPathReadsGeneric(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"balance":99}}`))
	}))
	defer server.Close()
	res := Get(context.Background(), Request{
		Name: "relay", BaseURL: server.URL + "/v1", BalanceURL: server.URL + "/custom",
		Key: "k",
	}, "")
	if !res.OK() || res.Text != "$99.00" || res.Source != "configured" {
		t.Fatalf("get = %+v", res)
	}
}

func TestGenericMeterLabelsAndUnits(t *testing.T) {
	parts := genericMeterParts([]byte(`{"rolling":{"limit":100,"used":30},"monthly":{"total":1000,"spent":900}}`))
	if len(parts) != 2 {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[0].Label != "5h" || parts[0].Text != "70.00" || parts[1].Label != "month" || parts[1].Text != "100.00" {
		t.Errorf("parts = %+v", parts)
	}
	if got := readMeterLabeled(parts); !strings.Contains(got, "5h 70.00") || !strings.Contains(got, "month 100.00") {
		t.Errorf("joined = %q", got)
	}
}

// readMeterLabeled is JoinParts, kept here so the case above reads plainly.
func readMeterLabeled(parts []Part) string { return JoinParts(parts) }
