package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

// Verifies: S2.7.6. Never replace a draft or send a login command as a prompt.
func TestPartnerSignInPause(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	d.session.Connection = "Gateway"
	d.session.Model = "claude-fixture"
	ch.run = &centerTask{status: "Working", prompt: "test"}
	ch.started = time.Now()
	press(c, "draft")
	p := &direct.SignInPause{Status: 503, InvalidGrant: true}
	ch.updateHarness(harnessEvent{Update: direct.Update{SignIn: p}})
	if got := screenText(t, c, 80, 24); !strings.Contains(got, "/login") || !strings.Contains(got, "/retry") || !ch.editing || ch.inspect != nil {
		t.Fatal(got)
	}
	press(c, "\x1b/login\r")
	if ch.inspect == nil || ch.inspect.signIn != p || !strings.Contains(d.inspection, "-claude-login") || !strings.Contains(d.inspection, "invalid_grant") || strings.Contains(d.inspection, "manager harness login") {
		t.Fatal(d.inspection)
	}
	press(c, "\x1b/retry\r")
	if d.signIn != p || ch.inspect == nil || ch.inspect.signIn != p {
		t.Fatal("unconfirmed retry")
	}
	press(c, "y")
	if d.signIn != nil || ch.run.status != "Retrying request" || ch.draft.GetText() != "draft" || d.session.Pending() != 0 || len(d.commands) != 0 || ch.inspect != nil {
		t.Fatal("lost draft or queued login")
	}
	press(c, "/retry\r")
	if ch.menu == nil || len(ch.commands()) != 0 {
		t.Fatal("stale retry available")
	}
}

// Verifies: S2.7.6.
func TestPartnerSignInCancel(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	stopped := false
	ch.run = &centerTask{cancel: func() { stopped = true }}
	ch.started = time.Now()
	ch.updateHarness(harnessEvent{Update: direct.Update{SignIn: &direct.SignInPause{Status: 401}}})
	press(c, "/login\r")
	if c.handle(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0)) || !stopped || ch.inspect != nil || !d.stopping {
		t.Fatal("cancel did not release review")
	}
}

// Verifies: S2.7.6.
func TestSignInInstructions(t *testing.T) {
	for _, tc := range []struct {
		connection, model, want, reject string
		status                          int
	}{
		{"ChatGPT", "gpt-test", "manager harness login", "cli-proxy-api", 401},
		{"Gateway", "gpt-test", "-codex-login", "manager harness login", 503},
		{"Gateway", "claude-test", "API key", "-claude-login", 401},
		{"Gateway", "other;run-fixture", "upstream", "run-fixture", 503},
		{"", "claude-test", "configured API", "cli-proxy-api", 401},
	} {
		text := signInHelp(tc.connection, tc.model, &direct.SignInPause{Status: tc.status})
		if !strings.Contains(text, tc.want) || strings.Contains(text, tc.reject) {
			t.Fatal(text)
		}
	}
}
