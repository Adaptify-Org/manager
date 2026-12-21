//go:build !darwin

package tests

import "runtime"

// onTerminal skips the test that calls it: these tests open a pseudo
// terminal only on macOS.
func (s sandbox) onTerminal(args ...string) string {
	s.t.Helper()
	s.t.Skipf("needs a pseudo terminal, which these tests open only on macOS, not on %s", runtime.GOOS)
	return ""
}
