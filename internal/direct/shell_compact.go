package direct

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	verboseGo     = regexp.MustCompile(`^go test( (-count=1|[A-Za-z0-9_./]+))* -v( (-count=1|[A-Za-z0-9_./]+))*$`)
	passedPair    = regexp.MustCompile(`(?m)^=== RUN   (Test[A-Za-z0-9_]+)\n--- PASS: (Test[A-Za-z0-9_]+) \(([0-9]+\.[0-9]+s)\)\n`)
	searchCommand = regexp.MustCompile(`^rg -n [A-Za-z0-9_./-]+( [A-Za-z0-9_./]+)+$`)
	numberedMatch = regexp.MustCompile(`^([A-Za-z0-9_./-]+):[0-9]+:`)
)

// Only after a complete private copy has been saved. Never run or rewrite the
// command. Unknown formats keep the existing preview, including its omissions.
func savedPreview(command, status, raw, base string) string {
	if !strings.HasSuffix(raw, "\n") || strings.ContainsAny(raw, "\x1b\r") {
		return base
	}
	var text string
	switch {
	case verboseGo.MatchString(command) && (status == "exit=0" || status == "exit=1"):
		text = passedPair.ReplaceAllStringFunc(raw, func(pair string) string {
			m := passedPair.FindStringSubmatch(pair)
			if m[1] != m[2] {
				return pair
			}
			return "PASS " + m[1] + " (" + m[3] + ")\n"
		})
		text = "[Go test: adjacent RUN/PASS pairs folded]\n" + text
	case searchCommand.MatchString(command) && status == "exit=0":
		rows := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
		var b strings.Builder
		fmt.Fprintf(&b, "[rg: all %d rows grouped by path]\n", len(rows))
		var prev string
		for _, row := range rows {
			m := numberedMatch.FindStringSubmatch(row)
			if m == nil {
				return base
			}
			if m[1] != prev {
				prev = m[1]
				fmt.Fprintf(&b, "[file: %s]\n", prev)
			}
			b.WriteString(row[len(prev)+1:])
			b.WriteByte('\n')
			if b.Len() >= len(base) {
				return base
			}
		}
		text = b.String()
	}
	if text != "" && len(text) < len(base) {
		return text
	}
	// Quote a missed diagnostic, never interpret it as the cause or as a
	// trusted event. Keep the existing excerpt, including earlier diagnostics.
	if strings.HasPrefix(status, "exit=") && status != "exit=0" && strings.Contains(raw, "fatal: ") {
		rows := strings.Split(raw, "\n")
		for i := len(rows) - 1; i >= 0; i-- {
			line := rows[i]
			if !strings.HasPrefix(line, "fatal: ") {
				continue
			}
			if len(line) <= 300 && !strings.Contains(base, line) {
				return base + fmt.Sprintf("\n[Additional output line %d]\n%s", i+1, line)
			}
			break
		}
	}
	return base
}
