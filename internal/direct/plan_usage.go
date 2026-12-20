package direct

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"manager/internal/project"
)

// Only the confirmed terminal action can request plan data. Never use these
// accounts to run a model or change Manager's connection.
func CheckAccountPlans(ctx context.Context) string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "Home directory unavailable."
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	clients := clientPlans(ctx, home)
	var rows []string
	for _, p := range clients {
		rows = append(rows, p.label+"\n"+p.report)
	}
	gateway := checkAccountPlans(ctx, filepath.Join(home, ".cli-proxy-api"), &http.Transport{DisableKeepAlives: true}, clients...)
	if gateway != "" {
		rows = append(rows, gateway)
	}
	return strings.Join(rows, "\n\n")
}

func checkAccountPlans(ctx context.Context, dir string, transport http.RoundTripper, clients ...clientPlan) string {
	client := &http.Client{
		Transport:     transport,
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if _, err := os.Lstat(dir); os.IsNotExist(err) && len(clients) > 0 {
		return ""
	}
	if project.CheckHome(dir) != nil {
		return "No private ~/.cli-proxy-api directory (0700)."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "Gateway accounts unavailable."
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".json") && (strings.HasPrefix(name, "claude-") || strings.HasPrefix(name, "codex-")) {
			names = append(names, name)
		}
	}
	if len(names) == 0 && len(clients) > 0 {
		return ""
	}
	if len(names) == 0 {
		return "No Claude or Codex gateway accounts found."
	}
	// Keep provider requests bounded and results in stable order, regardless
	// of which account finishes first. Each worker returns display text only.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	rows := make([]string, len(names))
	var wg sync.WaitGroup
	workers := min(4, len(names))
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(names); j += workers {
				name := names[j]
				provider, _, _ := strings.Cut(name, "-")
				label := "Claude"
				if provider == "codex" {
					label = "Codex"
				}
				// The gateway names files provider-email[-plan].json. Only
				// display a short hint and an opaque suffix, never a path.
				if hint := planHint.FindStringSubmatch(name); hint != nil {
					label += " " + hint[1] + "…"
				}
				label += " · " + fingerprint(name)[:6]
				if text := readPlan(ctx, client, filepath.Join(dir, name), provider, clients); text != "" {
					rows[j] = label + " · gateway\n" + text
				}
			}
		})
	}
	wg.Wait()
	return strings.Join(slices.DeleteFunc(rows, func(row string) bool { return row == "" }), "\n\n")
}

const (
	claudePlanURL = "https://api.anthropic.com/api/oauth/usage"
	codexPlanURL  = "https://chatgpt.com/backend-api/wham/usage"
)

var planHint = regexp.MustCompile(`^(?:claude|codex)-([a-zA-Z0-9]{1,3})[^@]+@`)
var planAccountID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func readPlan(ctx context.Context, client *http.Client, path, provider string, clients []clientPlan) string {
	const unsafe = "Not checked · private file required"
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return unsafe
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return unsafe
	}
	if st := info.Sys().(*syscall.Stat_t); st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return unsafe
	}
	// Decode only the fields needed for one provider GET. In particular,
	// never honor endpoints, proxy configuration or headers in a file.
	var a struct {
		Type      string `json:"type"`
		Disabled  bool   `json:"disabled"`
		Access    string `json:"access_token"`
		AccountID string `json:"account_id"`
		Email     string `json:"email"`
		Org       string `json:"organization_uuid"`
	}
	dec := json.NewDecoder(io.LimitReader(f, 1<<20))
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || a.Type != provider {
		return "Invalid account record"
	}
	// Do not classify a stale gateway copy as a second subscription. A
	// different organization on the same email is a different account.
	for _, p := range clients {
		if provider == "codex" && p.codexID != "" && p.codexID == a.AccountID {
			return ""
		}
		if provider == "claude" && p.email != "" && strings.EqualFold(p.email, a.Email) && (a.Org == "" || p.org == a.Org) {
			return ""
		}
	}
	if a.Disabled {
		return "Disabled · not checked"
	}
	if a.Access == "" {
		return "Sign-in needed"
	}
	var target string
	switch provider {
	case "claude":
		target = claudePlanURL
	case "codex":
		target = codexPlanURL
	default:
		return "Unsupported provider"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "Check unavailable"
	}
	req.Header.Set("Authorization", "Bearer "+a.Access)
	req.Header.Set("Accept", "application/json")
	if provider == "claude" {
		req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	} else if planAccountID.MatchString(a.AccountID) {
		req.Header.Set("ChatGPT-Account-Id", a.AccountID)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "Provider unavailable"
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return "Quota unknown · gateway HTTP 401"
	case http.StatusForbidden:
		return "Usage access denied"
	case http.StatusTooManyRequests:
		return "Usage check throttled · retry later"
	case http.StatusOK:
	default:
		return fmt.Sprintf("Usage unavailable · HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10+1))
	if err != nil || len(data) > 256<<10 {
		return "Unreadable usage report"
	}
	return formatAccountPlan(provider, data)
}

type claudePlanWindow struct {
	Used    *float64 `json:"utilization"`
	Precise *float64 `json:"utilization_precise"`
	Reset   string   `json:"resets_at"`
}
type codexPlanWindow struct {
	Used    *float64 `json:"used_percent"`
	Seconds int64    `json:"limit_window_seconds"`
	Reset   int64    `json:"reset_at"`
}

const noUsage = "Quota unknown · no data"

func windowLabel(index int, seconds int64) string {
	switch {
	case seconds > 0 && seconds%86400 == 0:
		return fmt.Sprintf("%dd", seconds/86400)
	case seconds > 0 && seconds%3600 == 0:
		return fmt.Sprintf("%dh", seconds/3600)
	case index == 0:
		return "Primary"
	default:
		return "Secondary"
	}
}

func remaining(label string, used *float64, reset time.Time) string {
	if used == nil || *used < 0 || *used > 100 {
		return ""
	}
	if !reset.IsZero() && reset.Before(time.Now()) {
		return label + "  Reset passed · recheck"
	}
	left := math.Round((100-*used)*10) / 10
	line := fmt.Sprintf("%s  %g%% left", label, left)
	if *used == 100 {
		line = label + "  0% left · limit reached"
	}
	if !reset.IsZero() && reset.Year() < 2200 {
		line += " · " + reset.Local().Format("Jan 02 15:04")
	}
	return line
}

func codexWindows(windows ...codexPlanWindow) []string {
	var lines []string
	for i, w := range windows {
		var reset time.Time
		if w.Reset > 0 {
			reset = time.Unix(w.Reset, 0)
		}
		line := remaining(windowLabel(i, w.Seconds), w.Used, reset)
		if line == "" {
			continue
		}
		if w.Seconds == 7*86400 {
			lines = append([]string{line}, lines...)
		} else {
			lines = append(lines, line)
		}
	}
	return lines
}

func formatAccountPlan(provider string, data []byte) string {
	var lines []string
	switch provider {
	case "claude":
		var report struct {
			Short  claudePlanWindow `json:"five_hour"`
			Week   claudePlanWindow `json:"seven_day"`
			Sonnet claudePlanWindow `json:"seven_day_sonnet"`
			Opus   claudePlanWindow `json:"seven_day_opus"`
			Apps   claudePlanWindow `json:"seven_day_oauth_apps"`
		}
		if json.Unmarshal(data, &report) == nil {
			window := func(name string, w claudePlanWindow) {
				reset, _ := time.Parse(time.RFC3339, w.Reset)
				// Use the display precision unless the provider says the window is exhausted.
				if w.Used != nil && *w.Used >= 0 && *w.Used < 100 && w.Precise != nil && *w.Precise >= 0 && *w.Precise < 100 {
					w.Used = w.Precise
				}
				if line := remaining(name, w.Used, reset); line != "" {
					lines = append(lines, line)
				}
			}
			window("7d", report.Week)
			window("5h", report.Short)
			window("Sonnet 7d", report.Sonnet)
			window("Opus 7d", report.Opus)
			window("Apps 7d", report.Apps)
		}
	case "codex":
		var report struct {
			Limits struct {
				Primary   codexPlanWindow `json:"primary_window"`
				Secondary codexPlanWindow `json:"secondary_window"`
				Allowed   *bool           `json:"allowed"`
			} `json:"rate_limit"`
		}
		if json.Unmarshal(data, &report) == nil {
			if report.Limits.Allowed != nil && !*report.Limits.Allowed {
				lines = append(lines, "Included usage blocked")
			}
			lines = append(lines, codexWindows(report.Limits.Primary, report.Limits.Secondary)...)
		}
	}
	if len(lines) == 0 {
		return noUsage
	}
	return strings.Join(lines, "\n")
}
