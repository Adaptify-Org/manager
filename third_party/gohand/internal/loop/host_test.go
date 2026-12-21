package loop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

// Each provider failure says what happened and, where one exists, the next step, without the provider's body.
func TestProviderErrorSaysWhatToDo(t *testing.T) {
	const private = "private-account"
	for _, c := range []struct {
		status     int
		code, want string
	}{
		{503, "auth_unavailable", "gateway has no working sign-in (HTTP 503 · auth_unavailable) · sign in again at the gateway"},
		{404, "model_not_found", "model not found (HTTP 404) · check /models"},
		{402, "", "provider quota exhausted (HTTP 402) · check your plan or billing"},
		{401, "", "provider rejected credentials (HTTP 401) · check the API key or sign in again"},
		{403, "", "provider denied access (HTTP 403) · check this account's access to the model"},
		{429, "", "provider rate or usage limit (HTTP 429) · wait, then retry"},
		{200, "", "provider reply was incomplete or unreadable · retry the turn"},
		{502, "", "provider unavailable (HTTP 502) · retry shortly, or check /models"},
		{400, "", "provider rejected request (HTTP 400) · check /models"},
	} {
		if got := (&Host{}).providerError(&ModelError{Status: c.status, Code: c.code, Body: private}).Error(); got != c.want {
			t.Errorf("HTTP %d %s: got %q, want %q", c.status, c.code, got, c.want)
		}
	}
}

// A turn that ends without a reply says why in plain words.
func TestStopErrorNamesTheReason(t *testing.T) {
	for status, want := range map[string]string{
		"context_full":        "model turn stopped · context full · ask the agent to trim its context, or /clear",
		"stopped_usage_limit": "model turn stopped · plan usage limit reached",
		"stopped_refusal":     "model turn stopped · the model refused this request",
		"stopped_max_turns":   "model turn stopped · turn limit reached",
		"stopped_max_cost":    "model turn stopped · cost limit reached",
		"error":               "model turn stopped (error)",
	} {
		if got := stopError(status).Error(); got != want {
			t.Errorf("%s: got %q, want %q", status, got, want)
		}
	}
}

// A connection failure shown by the host names its kind and never quotes the transport error.
func TestProviderErrorNamesConnectionCause(t *testing.T) {
	const private = "private.example:8443"
	wrap := func(err error) error { return fmt.Errorf("dial tcp %s: %w", private, err) }
	for _, c := range []struct {
		name    string
		err     error
		started bool
		want    string
	}{
		{"stalled", &common.StreamStalled{Msg: private}, true, "the reply stalled"},
		{"timeout", wrap(context.DeadlineExceeded), false, "no answer in time"},
		{"refused", wrap(syscall.ECONNREFUSED), false, "connection refused"},
		{"dns", &net.DNSError{Err: "no such host", Name: private}, false, "address not found (DNS)"},
		{"unreachable", wrap(syscall.ENETUNREACH), false, "network unreachable"},
		{"closed", wrap(io.EOF), false, "closed without a reply"},
		{"reset", wrap(syscall.ECONNRESET), false, "connection dropped"},
		{"cut", wrap(io.ErrUnexpectedEOF), true, "cut before the reply finished"},
		{"interrupted", &common.StreamInterrupted{Msg: private}, true, "cut before the reply finished"},
		{"sign-in", &auth.AuthError{Msg: private}, false, "sign-in refresh failed"},
		{"unknown", errors.New(private), false, "check service and network"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := NewModelError(0, connectionProblem(c.err, c.started))
			e.Cause = connectionCause(c.err, c.started)
			got := (&Host{}).providerError(e).Error()
			if got != "provider connection failed · "+c.want || strings.Contains(got, private) {
				t.Fatalf("got %q, want cause %q", got, c.want)
			}
		})
	}
}
