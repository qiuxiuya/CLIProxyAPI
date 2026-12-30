package steady

import (
	"os"
	"testing"
)

// TestMain runs the tests in a temporary home so no test reads or writes the
// user's real files.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "cpa-steady-test-")
	if err != nil {
		panic(err)
	}
	oldHome, hadHome := os.LookupEnv("HOME")
	_ = os.Setenv("HOME", tmp)
	code := m.Run()
	if hadHome {
		_ = os.Setenv("HOME", oldHome)
	} else {
		_ = os.Unsetenv("HOME")
	}
	_ = os.RemoveAll(tmp)
	os.Exit(code)
}
