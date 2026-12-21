package direct

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Identity fields are used only for matching in this check. Never transfer
// credentials between a gateway and the client that owns a subscription.
type clientPlan struct {
	label, report       string
	email, org, codexID string
}

var profileName = regexp.MustCompile(`^\.claude-[a-zA-Z0-9_]{1,24}$`)

func claudeProfiles(home string) []string {
	profiles := []string{""}
	if path := os.Getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(path) {
		profiles = append(profiles, filepath.Clean(path))
	}
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if !e.IsDir() || !profileName.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(home, e.Name())
		if _, err := os.Lstat(filepath.Join(path, "last-rate-limits.json")); err == nil && !slices.Contains(profiles, path) {
			profiles = append(profiles, path)
		}
	}
	return profiles
}

func clientPlans(ctx context.Context, home string) []clientPlan {
	var plans []clientPlan
	if exe, err := claudeExecutable(); err == nil {
		seen := map[string]bool{}
		for _, profile := range claudeProfiles(home) {
			if ctx.Err() != nil {
				break
			}
			p, ok := claudePlan(ctx, exe, profile)
			if !ok {
				continue
			}
			id := fingerprint(p.email, p.org)
			if !seen[id] {
				plans = append(plans, p)
				seen[id] = true
			}
		}
	}
	if exe, err := clientExecutable("codex"); err == nil {
		plans = append(plans, codexPlan(ctx, exe, home))
	}
	return plans
}

// SDK get_usage is a control request, not a user message. Skip the SDK's
// seven-day transcript scan; only provider windows are relevant here.
func claudePlan(ctx context.Context, exe, profile string) (clientPlan, bool) {
	dir, err := os.MkdirTemp("", "manager-plan-")
	if err != nil {
		return clientPlan{}, false
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := claudeProfileStatus(ctx, exe, dir, profile)
	if err != nil {
		return clientPlan{}, false
	}
	name := "default"
	if profile != "" {
		name = "custom"
		if base := filepath.Base(profile); profileName.MatchString(base) {
			name = base
		}
	}
	p := clientPlan{label: "Claude " + strings.ToUpper(info.SubscriptionType) + " · " + name, email: strings.ToLower(info.Email), org: info.OrgID, report: "Signed in · quota unknown"}
	cmd, err := claudeProfileCommand(ctx, exe, dir, profile, true, "--safe-mode", "-p", "--tools", "", "--no-session-persistence", "--permission-mode", "dontAsk", "--disable-slash-commands", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	if err != nil {
		return p, true
	}
	cmd.Stdin = strings.NewReader(`{"type":"control_request","request_id":"plan","request":{"subtype":"get_usage","skip_behaviors":true}}` + "\n")
	var out commandOutput
	cmd.Stdout = &out
	if cmd.Run() != nil || out.truncated {
		return p, true
	}
	scan := bufio.NewScanner(&out.buf)
	for scan.Scan() {
		var msg struct {
			Type     string
			Response struct {
				Subtype string
				ID      string `json:"request_id"`
				Value   struct {
					Available bool            `json:"rate_limits_available"`
					Limits    json.RawMessage `json:"rate_limits"`
				} `json:"response"`
			}
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil || msg.Type != "control_response" {
			continue
		}
		r := msg.Response
		if r.ID == "plan" && r.Subtype == "success" && r.Value.Available {
			if text := formatAccountPlan("claude", r.Value.Limits); text != noUsage {
				p.report = text
			}
		}
	}
	return p, true
}

// The Codex app-server owns sign-in. Never start a thread, submit a turn,
// or pass API keys, project configuration or chat data to it.
type nativeWindow struct {
	UsedPercent                  *float64
	WindowDurationMins, ResetsAt int64
}

func (w nativeWindow) planWindow() codexPlanWindow {
	return codexPlanWindow{Used: w.UsedPercent, Seconds: w.WindowDurationMins * 60, Reset: w.ResetsAt}
}

func codexPlan(parent context.Context, exe, home string) clientPlan {
	p := clientPlan{label: "Codex · CLI", report: "Quota unknown"}
	dir, err := os.MkdirTemp("", "manager-plan-")
	if err != nil {
		return p
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "app-server", "--stdio")
	cmd.Dir = dir
	// The npm launcher can spawn a native child. Cancel both on timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	path := "/usr/bin:/bin"
	if node, err := clientExecutable("node"); err == nil && !strings.ContainsRune(node, os.PathListSeparator) {
		path = filepath.Dir(node) + ":" + path
	}
	cmd.Env = []string{"HOME=" + home, "USER=" + os.Getenv("USER"), "TMPDIR=" + dir, "PATH=" + path}
	if root := os.Getenv("CODEX_HOME"); filepath.IsAbs(root) {
		cmd.Env = append(cmd.Env, "CODEX_HOME="+root)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return p
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return p
	}
	if cmd.Start() != nil {
		return p
	}
	defer func() {
		in.Close()
		out.Close()
		cancel()
		cmd.Wait()
	}()
	fmt.Fprintln(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"manager","version":"1.0","title":"Manager"}}}`)
	scan := bufio.NewScanner(io.LimitReader(out, 1<<20))
	scan.Buffer(nil, 256<<10)
	for scan.Scan() {
		var msg struct {
			ID     int
			Error  json.RawMessage
			Result json.RawMessage
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil {
			continue
		}
		if len(msg.Error) > 0 {
			return p
		}
		if len(msg.Result) == 0 {
			continue
		}
		switch msg.ID {
		case 1:
			fmt.Fprintln(in, `{"method":"initialized","params":{}}`)
			fmt.Fprintln(in, `{"id":2,"method":"account/rateLimits/read","params":null}`)
		case 2:
			var result struct {
				AccountID            string
				OrdinaryUsageAllowed *bool
				RateLimits           struct {
					Primary, Secondary nativeWindow
					PlanType           string
				}
			}
			if json.Unmarshal(msg.Result, &result) != nil {
				return p
			}
			p.codexID = result.AccountID
			r := result.RateLimits
			if slices.Contains([]string{"pro", "plus", "free", "team", "business", "enterprise"}, r.PlanType) {
				p.label = "Codex " + strings.ToUpper(r.PlanType) + " · CLI"
			}
			var lines []string
			if result.OrdinaryUsageAllowed != nil && !*result.OrdinaryUsageAllowed {
				lines = append(lines, "Included usage blocked")
			}
			lines = append(lines, codexWindows(r.Primary.planWindow(), r.Secondary.planWindow())...)
			if len(lines) != 0 {
				p.report = strings.Join(lines, "\n")
			}
			return p
		}
	}
	return p
}
