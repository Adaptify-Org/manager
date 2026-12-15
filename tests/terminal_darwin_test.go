package tests

import (
	"io"
	"strings"

	"manager/internal/testenv"
)

// onTerminal runs a command with its standard output and error on a
// pseudo terminal, as an operator runs it at a prompt, and returns what
// the terminal shows with its line ends as "\n". Only there does inspect
// print its text view: piped, it prints JSON.
func (s sandbox) onTerminal(args ...string) (string, bool) {
	s.t.Helper()
	testenv.NeedTerminal(s.t)
	keys, tty := pseudoTerminal(s.t)
	cmd := s.command(s.t.Context(), args...)
	cmd.Stdout, cmd.Stderr = tty, tty
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	tty.Close()
	screen, _ := io.ReadAll(keys)
	if err := cmd.Wait(); err != nil {
		s.t.Fatalf("%v: %s %v", args, screen, err)
	}
	return strings.ReplaceAll(string(screen), "\r\n", "\n"), true
}
