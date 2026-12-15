//go:build !darwin

package tests

// onTerminal reports false where the tests open no pseudo terminal.
func (s sandbox) onTerminal(args ...string) (string, bool) {
	return "", false
}
