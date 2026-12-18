// Satisfies: S2.7.6.
package cli

import (
	"fmt"
	"strings"

	"manager/internal/direct"
)

// Only use fixed, local instructions. Neither a provider error message nor
// a model ID can supply a shell command, URL, or credentials.
func signInHelp(connection, model string, p *direct.SignInPause) string {
	var b strings.Builder
	if p != nil {
		b.WriteString("Turn paused")
		if p.Status != 0 {
			fmt.Fprintf(&b, " · HTTP %d", p.Status)
		}
		if p.InvalidGrant {
			b.WriteString(" · invalid_grant")
		}
		b.WriteString("\n\n")
	}
	switch connection {
	case "Claude":
		b.WriteString("Claude Code · run this in another terminal with the same profile and Pro or Max account:\n\nclaude auth login\n\nVerify with claude auth status. Keep usage credits off in Claude Settings → Usage to avoid extra charges.")
	case "ChatGPT":
		b.WriteString("Manager ChatGPT · in another terminal, sign in with the same account:\n\nmanager harness login\n\nIf another terminal is already signing in, wait for it. Do not log out first.")
	case "Gateway":
		b.WriteString("Local gateway · Manager's ChatGPT login is separate. ")
		if p != nil && p.Status == 401 && !p.InvalidGrant {
			b.WriteString("Check the gateway's API key and service. Changing a key in another shell does not change this process.")
		} else {
			b.WriteString("Renew the upstream account in another terminal using the gateway's own configuration.")
			// CLIProxyAPI is one possible loopback gateway. Show examples, not
			// executable actions: a model alias is not proof of the upstream.
			flag := ""
			switch id := strings.ToLower(model); {
			case strings.HasPrefix(id, "claude-"):
				flag = "-claude-login"
			case strings.HasPrefix(id, "gpt-") || strings.HasPrefix(id, "codex-"):
				flag = "-codex-login"
			}
			if flag != "" {
				fmt.Fprintf(&b, "\n\nIf using CLIProxyAPI with the default home config:\ncli-proxy-api -config ~/.cli-proxy-api/config.yaml %s", flag)
			}
		}
	default:
		b.WriteString("Check authentication at the configured API or gateway. Renew upstream access there. Manager cannot replace this process's API key or switch accounts for this chat.")
	}
	if p != nil {
		b.WriteString("\n\nRetry sends the failed request again to the same connection and model. Completed tools are not replayed. Usage may be billed. Ctrl-C stops the turn.")
	}
	return b.String()
}

func (ch *centerChat) reviewSignIn(editing bool) {
	d := ch.direct
	d.title = "Sign-in help"
	d.undo = false
	d.inspection = signInHelp(d.session.Connection, d.session.Model, d.signIn)
	ch.inspect = &signatureView{page: "context", wasEditing: editing, signIn: d.signIn}
	ch.editing = false
}

func (ch *centerChat) signInKey(key string) {
	v, d := ch.inspect, ch.direct
	switch key {
	case "y":
		if ch.run == nil || d.stopping || d.signIn != v.signIn {
			v.notice = "Request no longer waiting"
			return
		}
		p := d.signIn
		d.signIn = nil
		ch.run.status = "Retrying request"
		p.Retry()
	case "Esc", "h", "q", "n":
	default:
		return
	}
	ch.inspect = nil
	ch.editing = v.wasEditing
}
