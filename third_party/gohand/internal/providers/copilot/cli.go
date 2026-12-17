package copilot

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// Command is `gohand copilot login|logout|status`: the parts of freehand's CLI (login_copilot, cmd_logout and the
// Copilot line of cmd_status) that the runtime's Copilot support serves. It returns the process exit code.
func Command(args []string, in *os.File, out, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "usage: gohand copilot login [--allow-plaintext] | logout | status")
		return 2
	}
	switch args[0] {
	case "login":
		return login(args[1:], in, out, errw)
	case "logout":
		result, err := Invoke("logout", nil, 300, nil)
		if err != nil {
			fmt.Fprintf(errw, "Copilot sign-out failed: %s\n", err)
			return 1
		}
		fmt.Fprintln(out, "Removed the active Copilot-managed sign-in. Credentials are managed by the official SDK runtime.")
		if o, _ := result.(*jsonx.Object); o != nil {
			if a, _ := o.Get("authenticated"); pyx.Truthy(a) {
				fmt.Fprintln(out, "Another credential source remains active; check COPILOT_GITHUB_TOKEN, GH_TOKEN and gh auth.")
			}
		}
		fmt.Fprintln(out, "To revoke authorization, use GitHub Settings > Applications > Authorized OAuth Apps.")
		return 0
	case "status":
		if Ready() {
			fmt.Fprintln(out, "GitHub Copilot: configured (official runtime verifies credentials when used).")
			return 0
		}
		return 1
	}
	fmt.Fprintf(errw, "unknown copilot command %q\n", args[0])
	return 2
}

func login(args []string, in *os.File, out, errw io.Writer) int {
	allow := false
	for _, a := range args {
		if a == "--allow-plaintext" {
			allow = true
		}
	}
	if !allow {
		// Asked before the device code, so that an authorization on GitHub is never thrown away by a later "no".
		fmt.Fprintln(out, StorageNotice())
		if st, err := in.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			fmt.Fprintln(errw, "Copilot sign-in needs your agreement to that: pass --allow-plaintext, or use a supported "+
				"environment token; see docs/copilot.md.")
			return 1
		}
		fmt.Fprint(out, "Keep the sign-in in that file? [y/N] ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "Nothing was saved.")
			return 1
		}
	}
	notify := func(m *jsonx.Object) error {
		if l, _ := m.Get("login"); pyx.Truthy(l) {
			if lo, ok := l.(*jsonx.Object); ok {
				url, _ := lo.Get("url")
				code, _ := lo.Get("code")
				fmt.Fprintf(out, "Open %s and enter code %s.\n", pyx.Str(url), pyx.Str(code))
			}
		}
		return nil
	}
	fmt.Fprintln(out, "Starting the official Copilot runtime (first use may download it).")
	res, err := Invoke("login", notify, 600, jsonx.Obj("allow_plaintext", true))
	o, _ := res.(*jsonx.Object)
	if err != nil {
		fmt.Fprintf(errw, "Copilot sign-in failed: %s\n", err)
		return 1
	}
	if o == nil || !pyx.Truthy(func() any { v, _ := o.Get("authenticated"); return v }()) {
		fmt.Fprintln(errw, "GitHub Copilot sign-in was not completed.")
		return 1
	}
	who := "your GitHub account"
	if l, _ := o.Get("login"); pyx.Truthy(l) {
		who = pyx.Str(l)
	}
	fmt.Fprintf(out, "Signed in with GitHub Copilot as %s.\n", who)
	fmt.Fprintln(out, "Requests use your Copilot subscription and are subject to its usage limits and billing.")
	fmt.Fprintln(out, "Use `gohand` with \"provider\": \"copilot\" in config.json.")
	return 0
}
