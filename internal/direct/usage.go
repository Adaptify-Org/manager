package direct

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	gohand "github.com/SARTHAK2511/GoHand"
	"manager/internal/harness"
	"manager/internal/privatejson"
)

type usageCounts struct {
	Calls   int64 `json:"model_calls"`
	Input   int64 `json:"input_tokens"`
	Output  int64 `json:"output_tokens"`
	Cached  int64 `json:"cached_tokens"`
	Samples int64 `json:"manager_input_samples"`
	Outputs int64 `json:"manager_output_samples"`
	Hits    int64 `json:"manager_cache_samples"`
}

// A small private sidecar keeps account reporting independent of transcript
// size. It is never used to select a connection, resume, or grant access.
type sessionUsage struct {
	Account     string
	Turns       int
	Partial     bool
	Recent      []usageSample `json:",omitempty"`
	usageCounts               // lifetime counters in older indexes have no reliable dates
}

type usageSample struct {
	At int64
	usageCounts
}

const usageWeek = 7 * 24 * time.Hour

func (s *sessionUsage) record(now time.Time, counts usageCounts) {
	if counts.Calls == 0 || !counts.valid() {
		s.Partial = true
		return
	}
	cutoff := now.Add(-usageWeek).Unix()
	s.Recent = slices.DeleteFunc(s.Recent, func(v usageSample) bool { return v.At <= cutoff })
	s.Recent = append(s.Recent, usageSample{At: now.Unix(), usageCounts: counts})
	if len(s.Recent) > 8192 {
		s.Recent = s.Recent[len(s.Recent)-8192:]
		s.Partial = true
	}
}

// A resume, fork or file rewrite cannot move old usage into this week.
func (s *sessionUsage) addRecent(u *sessionUsage, now time.Time) {
	s.Partial = s.Partial || u.Partial || u.Calls > 0
	cutoff := now.Add(-usageWeek).Unix()
	for _, v := range u.Recent {
		if v.At > now.Unix() {
			s.Partial = true
			continue
		}
		if v.At > cutoff {
			s.add(v.usageCounts)
		}
	}
}

var usageAccount = regexp.MustCompile(`^(ChatGPT|Claude|Gateway|API) [0-9a-f]{12}$`)

func accountLabel(base, key string) string {
	// Use the same registration prefix as `manager harness status`. Both
	// subscription adapters bind with opaque hashes, not access tokens.
	if len(key) == 64 {
		switch {
		case base == "chatgpt:"+chatGPTBase:
			return "ChatGPT " + key[:12]
		case strings.HasPrefix(base, claudeProtocol+":"):
			return "Claude " + key[:12]
		}
	}
	kind := "API"
	if b, k := localGateway(); k != "" && b == base && k == key {
		kind = "Gateway"
	}
	return kind + " " + fingerprint("usage", base, key)[:12]
}

func engineCounts(state *engineState) (u usageCounts) {
	if state != nil && json.Unmarshal([]byte(state.Meta), &u) == nil {
		return u
	}
	return usageCounts{}
}

func lastCounts(t harness.Tokens) usageCounts {
	u := usageCounts{Calls: 1, Input: t.Input, Output: t.Output}
	if t.Input > 0 {
		u.Samples = 1
	}
	if t.Output > 0 {
		u.Outputs = 1
	}
	if t.CacheKnown {
		u.Hits, u.Cached = 1, t.Cached
	}
	return u
}

// GoHand keeps cumulative model counters across /fork. Charge only the
// difference for each committed turn, not the inherited conversation.
func (u usageCounts) minus(prev usageCounts) usageCounts {
	return usageCounts{Calls: u.Calls - prev.Calls, Input: u.Input - prev.Input, Output: u.Output - prev.Output, Cached: u.Cached - prev.Cached, Samples: u.Samples - prev.Samples, Outputs: u.Outputs - prev.Outputs, Hits: u.Hits - prev.Hits}
}

func (u usageCounts) valid() bool {
	return u.Calls >= 0 && u.Calls <= 1<<32 && u.Input >= 0 && u.Input <= 1<<50 && u.Output >= 0 && u.Output <= 1<<50 && u.Cached >= 0 && u.Cached <= u.Input && u.Samples >= 0 && u.Samples <= u.Calls && u.Outputs >= 0 && u.Outputs <= u.Calls && u.Hits >= 0 && u.Hits <= u.Calls
}

func (s *sessionUsage) add(u usageCounts) {
	if !u.valid() || u.Calls == 0 {
		s.Partial = true
		return
	}
	s.Calls += u.Calls
	s.Input += u.Input
	s.Output += u.Output
	s.Cached += u.Cached
	s.Samples += u.Samples
	s.Outputs += u.Outputs
	s.Hits += u.Hits
}

func readUsage(dir string) (*sessionUsage, error) {
	return privatejson.Read[sessionUsage](filepath.Join(dir, "usage.json"), 2<<20)
}

func (s *session) saveUsage() {
	if s.usage.Account == "" {
		return
	}
	s.usage.Turns = len(s.saved.Transcript.History)
	if data, err := json.Marshal(s.usage); err == nil {
		_ = writeState(s.dir, "usage.json", data)
	}
}

func (s *session) loadUsage(account string) {
	u, err := readUsage(s.dir)
	if err == nil && u.Account == account && u.Turns == len(s.saved.Transcript.History) && u.valid() {
		s.usage = *u
		return
	}
	// Never date pre-index tokens by the last time the chat was opened.
	s.usage = sessionUsage{Account: account, Partial: len(s.saved.Transcript.History) > 0}
	if s.usage.Partial {
		s.saveUsage()
	}
}

// AccountUsageReader captures only the UI-owned account label. The background
// reader never borrows the running worker, calls a provider, or opens chats.
func (chat *Chat) AccountUsageReader() func() string {
	active := chat.account
	return func() string { return accountUsage(active) }
}

func accountUsage(active string) string {
	totals := map[string]*sessionUsage{}
	row := func(id string) *sessionUsage {
		if totals[id] == nil {
			totals[id] = &sessionUsage{Account: id}
		}
		return totals[id]
	}
	if active != "" {
		row(active)
	}
	if b, k := localGateway(); k != "" {
		row(accountLabel(b, k))
	}
	if b, k := os.Getenv("MANAGER_BASE_URL"), os.Getenv("MANAGER_API_KEY"); b != "" && k != "" && active == "" {
		row(accountLabel(b, k))
	}
	loginErr := withChatGPT(func(store *gohand.ChatGPTStore) error {
		ids, err := store.RegistrationIDs()
		for _, id := range ids {
			row(accountLabel("chatgpt:"+chatGPTBase, id))
		}
		return err
	})
	now := time.Now()
	missing := 0
	err := walkSessions(func(dir string) {
		u, err := readUsage(dir)
		if err != nil || !usageAccount.MatchString(u.Account) || !u.valid() || u.Turns < 0 {
			if _, err := os.Lstat(filepath.Join(dir, "session.json")); err == nil {
				missing++
			}
			return
		}
		row(u.Account).addRecent(u, now)
	})
	if err != nil {
		return "Local usage unavailable."
	}
	var ids []string
	for id := range totals {
		if id != active {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	if active != "" {
		ids = append([]string{active}, ids...)
	}
	var b strings.Builder
	for _, id := range ids {
		u := totals[id]
		b.WriteString(id)
		if id == active {
			b.WriteString(" · current")
		}
		if u.Calls == 0 {
			if u.Partial {
				b.WriteString("\nNo dated usage · last 7d\n\n")
			} else {
				b.WriteString("\nNo recorded usage · last 7d\n\n")
			}
			continue
		}
		count := func(value, samples int64) string {
			if samples == 0 {
				return "unknown"
			}
			if samples < u.Calls {
				return fmt.Sprintf("%d (partial)", value)
			}
			return fmt.Sprint(value)
		}
		fmt.Fprintf(&b, "\nInput   %s\nCached  %s\nOutput  %s\n", count(u.Input, u.Samples), count(u.Cached, u.Hits), count(u.Output, u.Outputs))
		if u.Partial {
			b.WriteString("Incomplete history\n")
		}
		b.WriteByte('\n')
	}
	if len(ids) == 0 {
		b.WriteString("No recorded accounts.\n\n")
	}
	if loginErr != nil {
		b.WriteString("ChatGPT sign-ins unavailable.\n")
	}
	if missing > 0 {
		fmt.Fprintf(&b, "%d chats not indexed. Undated totals excluded.\n", missing)
	}
	b.WriteString("Local saved turns only. Cached tokens are part of input. Not a bill or remaining quota.")
	return b.String()
}
