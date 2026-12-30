package redact

import (
	"strings"
	"testing"
)

// Only a placeholder this process made (its value is still in memory) is
// skipped. A lookalike the user typed — {{API_KEY_xxxxxxxx}} — is ordinary
// text and goes through the finders like any other value.
func TestLookalikePlaceholderIsNotSkipped(t *testing.T) {
	Forget()
	t.Cleanup(Forget)

	lb, rb := "{", "}"
	lookalike := lb + lb + "API_KEY_" + "kf" + "cg" + "7j" + "rk" + rb + rb

	mu.RLock()
	_, known := values[lookalike]
	mu.RUnlock()
	if known {
		t.Fatal("test precondition: the lookalike must not be a value of ours")
	}

	// The value inside the lookalike is a real key: a rule finds it, and
	// it is masked even though the text around it looks like a placeholder.
	secret := "sk-proj-" + "Ab3Cd4Ef5Gh6Ij7Kl8Mn9Op0Qr1"
	in := "apikey " + lookalike + " and " + secret
	out, n := Mask(in, Options{Secrets: true})
	if n == 0 || strings.Contains(out, secret) {
		t.Fatalf("secret inside a lookalike was left as written: n=%d %q", n, out)
	}

	// A placeholder we made is never re-masked.
	first, nFirst := Mask("key "+secret, Options{Secrets: true})
	if nFirst == 0 || first == "key "+secret {
		t.Fatalf("nothing masked: %q", first)
	}
	second, nSecond := Mask(first, Options{Secrets: true})
	if nSecond != 0 || second != first {
		t.Errorf("our own placeholder was masked again (%d): %q -> %q", nSecond, first, second)
	}
}

// A placeholder this process made, whose value is still remembered, is
// skipped even when a rule's pattern would match its body.
func TestKnownPlaceholderIsSkipped(t *testing.T) {
	Forget()
	t.Cleanup(Forget)

	body := "API_KEY_" + "kf" + "cg" + "7j" + "rk"
	p := "{{" + body + "}}"
	mu.Lock()
	values[p] = "sk-proj-value-that-was-masked-earlier"
	kinds["API_KEY"] = true
	mu.Unlock()

	out, n := Mask("apikey "+p, Options{Secrets: true})
	if n != 0 || out != "apikey "+p {
		t.Fatalf("a known placeholder was re-masked: n=%d %q", n, out)
	}
}
