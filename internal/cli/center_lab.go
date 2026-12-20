package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Local presentation only. Never invoke a checkout's lab executable, a shell,
// an Actor or a provider. The event loop is the only writer of panel state.
type labPanel struct {
	visible bool
	pending chan string
	text    string
}

func (l *labPanel) refresh() {
	if !l.visible || l.pending != nil {
		return
	}
	done := make(chan string, 1)
	l.pending = done
	go func() { done <- labResults() }()
}

// The JS runner publishes timestamped files by atomic rename. Only project
// fields that are suitable for display; omit state, raw checks and errors.
type labRecord struct {
	Name   string    `json:"name"`
	At     time.Time `json:"at"`
	OK     *bool     `json:"ok"`
	MS     int64     `json:"ms"`
	Checks []struct {
		Pass bool `json:"pass"`
	} `json:"checks"`
	Metrics map[string]float64 `json:"metrics"`
	Notes   []string           `json:"notes"`
}

var labFile = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d\.\d{3}Z-[a-f0-9]{8}\.([a-z][a-z0-9-]{0,47})\.json$`)

func labResults() string {
	const missing = "No local lab results. Run ./lab in the project root."
	const invalid = "Lab results unavailable in this directory."
	base, err := os.OpenRoot(".")
	if err != nil {
		return invalid
	}
	defer base.Close()
	for _, path := range []string{"bin", "bin/lab"} {
		info, err := base.Lstat(path)
		if os.IsNotExist(err) {
			return missing
		}
		if err != nil || !info.IsDir() {
			return invalid
		}
	}
	root, err := base.OpenRoot("bin/lab")
	if err != nil {
		return invalid
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return invalid
	}
	defer dir.Close()
	names, err := dir.Readdirnames(10001)
	if err != nil && err != io.EOF || len(names) > 10000 {
		return invalid
	}
	slices.Sort(names)
	slices.Reverse(names)
	var summary, details strings.Builder
	seen := map[string]bool{}
	scanned, remaining := 0, int64(4<<20)
	for _, name := range names {
		match := labFile.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		if scanned == 200 || len(seen) == 20 || remaining <= 0 {
			summary.WriteString("Recent results only\n")
			break
		}
		scanned++
		id := match[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		r, n := readLabRecord(root, name, min(1<<20, remaining))
		remaining -= n
		// Do not silently substitute an older success for a broken latest run.
		if r == nil || r.Name != id || r.OK == nil || r.At.IsZero() {
			fmt.Fprintf(&summary, "%s · unreadable\n", id)
			continue
		}
		passed := 0
		for _, c := range r.Checks {
			if c.Pass {
				passed++
			}
		}
		verdict := "FAIL"
		if *r.OK {
			verdict = "PASS"
		}
		fmt.Fprintf(&summary, "%s  %s  %d/%d  %d ms\n", id, verdict, passed, len(r.Checks), r.MS)
		fmt.Fprintf(&details, "\n%s · %s\n", id, r.At.Local().Format("02 Jan 15:04:05"))
		keys := make([]string, 0, len(r.Metrics))
		for k := range r.Metrics {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys[:min(12, len(keys))] {
			fmt.Fprintf(&details, "  %s: %g\n", labLabel(k), r.Metrics[k])
		}
		for _, note := range r.Notes[:min(3, len(r.Notes))] {
			fmt.Fprintln(&details, labLabel(note))
		}
	}
	if len(seen) == 0 {
		return missing
	}
	return "Lab · latest saved checks\n" + summary.String() + details.String()
}

func readLabRecord(root *os.Root, name string, limit int64) (*labRecord, int64) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, 0
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	n := int64(len(b))
	var r labRecord
	if err != nil || n > limit || json.Unmarshal(b, &r) != nil {
		return nil, n
	}
	return &r, n
}

func labLabel(text string) string {
	var b strings.Builder
	for _, r := range text {
		if b.Len() >= 240 {
			b.WriteString("…")
			break
		}
		if !unicode.IsPrint(r) {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}
