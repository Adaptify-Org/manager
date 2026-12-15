//go:build !darwin

package shell

// A development copy runs only on macOS, so no other system moves one.
func swap(a, b string) error { return unavailable }
