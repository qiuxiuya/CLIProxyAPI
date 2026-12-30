package redact

import "testing"

// The user's reported case: a lookalike placeholder pasted as text.
// After the fix, only placeholders this process made are skipped, so a
// lookalike is treated like any other text.
func TestLookalikeUserCase(t *testing.T) {
	Forget()
	t.Cleanup(Forget)

	// Built from fragments so tooling cannot rewrite the literal.
	lb, rb := "{", "}"
	lookalike := lb + lb + "API_" + "KEY_" + "kf" + "cg" + "7j" + "rk" + rb + rb
	in := "这是我的apikey " + lookalike

	o := Options{Secrets: true, Personal: true, Words: []string{"kfcg7jrk"}}
	out, n := Mask(in, o)
	t.Logf("in=%q places=%d n=%d out=%q", in, len(Places(in, o)), n, out)
	if n == 0 || out == in {
		t.Errorf("lookalike text was not masked: n=%d %q", n, out)
	}
}
