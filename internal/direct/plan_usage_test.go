package direct

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type planTransport func(*http.Request) (*http.Response, error)

func (f planTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPlanUsageAcrossAccounts(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"claude-alice@example.com.json": `{"type":"claude","access_token":"first","refresh_token":"not-used","url":"https://invalid.example"}`,
		"claude-bob@example.com.json":   `{"type":"claude","access_token":"second"}`,
		"claude-old.json":               `{"type":"claude","access_token":"third"}`,
		"codex-fourth.json":             `{"type":"codex","access_token":"fourth","account_id":"org-4"}`,
		"codex-disabled.json":           `{"type":"codex","disabled":true,"access_token":"disabled"}`,
		"codex-wrong.json":              `{"type":"claude","access_token":"wrong"}`,
		"codex-bak.json.disabled":       `{"type":"codex","access_token":"backup"}`,
		"other.json":                    `{"type":"codex","access_token":"other"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "codex-fourth.json"), filepath.Join(dir, "codex-link.json")); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	round := planTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.Method != "GET" || req.Body != nil {
			t.Error("not a read-only request")
		}
		resp := &http.Response{StatusCode: 200, Header: make(http.Header)}
		body := "sensitive failure reason"
		want := claudePlanURL
		switch req.Header.Get("Authorization") {
		case "Bearer first":
			body = `{"five_hour":{"utilization":0,"resets_at":"2031-02-14T08:30:00Z"},"seven_day":{"utilization":82.5},"seven_day_opus":{"utilization":46}}`
		case "Bearer second":
			resp.StatusCode = 401
		case "Bearer third":
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://other.invalid")
		case "Bearer fourth":
			want = codexPlanURL
			if req.Header.Get("ChatGPT-Account-Id") != "org-4" {
				t.Error("missing account header")
			}
			body = `{"rate_limit":{"primary_window":{"used_percent":24,"limit_window_seconds":18000,"reset_at":1900000000},"secondary_window":{"used_percent":100,"limit_window_seconds":604800}}}`
		default:
			t.Error("unexpected credential or redirect")
		}
		if req.URL.String() != want {
			t.Error("wrong destination")
		}
		resp.Body = io.NopCloser(strings.NewReader(body))
		return resp, nil
	})
	got := checkAccountPlans(t.Context(), dir, round)
	if calls.Load() != 4 {
		t.Fatalf("%d requests: %s", calls.Load(), got)
	}
	for _, v := range []string{"Claude ali…", "100% left", time.Date(2031, 2, 14, 8, 30, 0, 0, time.UTC).Local().Format("Jan 02 15:04"), "17.5% left", "Opus 7d  54% left", "Quota unknown · gateway HTTP 401", "HTTP 302", "5h  76% left", "7d  0% left", time.Unix(1900000000, 0).Local().Format("Jan 02 15:04"), "Disabled", "Invalid account", "private file required"} {
		if !strings.Contains(got, v) {
			t.Fatalf("missing %q: %s", v, got)
		}
	}
	for _, v := range []string{"@", "sensitive", "org-4", "not-used", "alice", "fourth"} {
		if strings.Contains(got, v) {
			t.Fatalf("private data in report: %s", got)
		}
	}
}

func TestPlanUsageUnknown(t *testing.T) {
	for _, report := range []string{`{}`, `{"five_hour":{"utilization":null}}`, `{"seven_day":{"utilization":-4}}`, `{"rate_limit":{"primary_window":{"used_percent":105}}}`, `bad`} {
		for _, provider := range []string{"claude", "codex"} {
			if got := formatAccountPlan(provider, []byte(report)); got != noUsage {
				t.Fatal(got)
			}
		}
	}
}

func TestRemainingPlanCapacity(t *testing.T) {
	got := formatAccountPlan("claude", []byte(`{"five_hour":{"utilization":1,"utilization_precise":0.7},"seven_day":{"utilization":100,"utilization_precise":99.9}}`))
	if !strings.HasPrefix(got, "7d  0% left · limit reached") || !strings.Contains(got, "5h  99.3% left") {
		t.Fatal(got)
	}
	if got := formatAccountPlan("claude", []byte(`{"seven_day":{"utilization":99,"resets_at":"2021-01-01T00:00:00Z"}}`)); strings.Contains(got, "%") || !strings.Contains(got, "Reset passed") {
		t.Fatal(got)
	}
}
