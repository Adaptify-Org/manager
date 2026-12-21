package wsclient

import (
	"errors"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// OSError is a socket failure with the text Python's OSError carries, because the agent logs it
// ("WebSocket connection failed ([Errno 61] Connection refused)", "the WebSocket closed before the response
// finished (timed out)"). It unwraps to the Go error, so errors.Is/As (syscall.Errno, os.ErrDeadlineExceeded,
// net.Error) still see the cause.
type OSError struct {
	Err error
	Msg string
}

func (e *OSError) Error() string { return e.Msg }
func (e *OSError) Unwrap() error { return e.Err }

// osError is str(exc) of what Python raises for the same failure: "[Errno N] strerror" for a system error, "timed
// out" for a socket timeout, the resolver's message for a failed lookup. Anything else keeps its text.
func osError(err error) error {
	if err == nil {
		return nil
	}
	var oe *OSError
	var cl *Closed
	if errors.As(err, &oe) || errors.As(err, &cl) {
		return err
	}
	var dns *net.DNSError
	var errno syscall.Errno
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded) || timeout(err):
		return &OSError{err, "timed out"}
	case errors.As(err, &dns):
		if runtime.GOOS == "darwin" {
			return &OSError{err, "[Errno 8] nodename nor servname provided, or not known"}
		}
		return &OSError{err, "[Errno -2] Name or service not known"}
	case errors.As(err, &errno):
		return &OSError{err, "[Errno " + strconv.Itoa(int(errno)) + "] " + capitalize(errno.Error())}
	}
	return err
}

func timeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// capitalize: Go's errno texts are libc's with a lower-case first letter.
func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError || !unicode.IsLower(r) {
		return s
	}
	return strings.ToUpper(string(r)) + s[n:]
}
