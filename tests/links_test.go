package tests

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// mdLink matches an inline Markdown link or image target: what stands
// between the parentheses after the closing bracket, up to an optional
// title.
var mdLink = regexp.MustCompile(`\]\(\s*<?([^)\s>]*)>?(?:\s+"[^"]*")?\s*\)`)

// mdHeading matches an ATX heading and its text.
var mdHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)

// inlineLink and codeSpan strip the formatting that GitHub drops from a
// heading's text before it makes the anchor.
var (
	inlineLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	codeSpan   = regexp.MustCompile("`+([^`]*)`+")
	htmlTag    = regexp.MustCompile(`<[^>]+>`)
)

// markdownLines yields the lines of a Markdown file outside fenced code
// blocks, with their line numbers, and inline code spans removed.
func markdownLines(text string) (lines []string, numbers []int) {
	fence := ""
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]+" \t") == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			for len(fence) < len(trimmed) && trimmed[len(fence)] == fence[0] {
				fence += fence[:1]
			}
			continue
		}
		lines = append(lines, line)
		numbers = append(numbers, i+1)
	}
	return lines, numbers
}

// anchor is GitHub's anchor for a heading's text: formatting removed,
// lowercase, every character that is not a letter, digit, space, hyphen
// or underscore dropped, and each space made a hyphen.
func anchor(heading string) string {
	heading = inlineLink.ReplaceAllString(heading, "$1")
	heading = codeSpan.ReplaceAllString(heading, "$1")
	heading = htmlTag.ReplaceAllString(heading, "")
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// anchors lists every heading anchor of a Markdown file, numbering a
// repeated one -1, -2 and on as GitHub does.
func anchors(text string) map[string]bool {
	seen := map[string]int{}
	out := map[string]bool{}
	lines, _ := markdownLines(text)
	for _, line := range lines {
		m := mdHeading.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		a := anchor(m[1])
		if n := seen[a]; n > 0 {
			out[a+"-"+strconv.Itoa(n)] = true
		} else {
			out[a] = true
		}
		seen[a]++
	}
	return out
}

func TestAnchor(t *testing.T) {
	for heading, want := range map[string]string{
		"Review an instance's changes":                 "review-an-instances-changes",
		"Upgrade to a version 3 connections.yaml":      "upgrade-to-a-version-3-connectionsyaml",
		"Claude subscription through the `claude` CLI": "claude-subscription-through-the-claude-cli",
		"If you know Docker":                           "if-you-know-docker",
		"Read more: [the plan](docs/PLAN.md)":          "read-more-the-plan",
	} {
		if got := anchor(heading); got != want {
			t.Errorf("anchor(%q) = %q, want %q", heading, got, want)
		}
	}
	got := anchors("# A\n## A\n```\n## A\n```\n### A\n")
	for _, a := range []string{"a", "a-1", "a-2"} {
		if !got[a] {
			t.Errorf("anchors miss %q in %v", a, got)
		}
	}
	if got["a-3"] {
		t.Error("a heading in a code block counted")
	}
}

// htmlLink matches the target of an href or src attribute in HTML.
var htmlLink = regexp.MustCompile(`(?:href|src)="([^"]*)"`)

// Every relative link and in-page anchor in README.md, docs/*.md and
// architecture.html points at a file or folder of the repository and, for
// a Markdown file, at one of its headings, so that a reader on GitHub
// never lands on nothing.
func TestDocumentationLinks(t *testing.T) {
	files, err := filepath.Glob("../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append([]string{"../README.md", "../architecture.html"}, files...)
	cache := map[string]map[string]bool{}
	headings := func(file string) map[string]bool {
		if a, ok := cache[file]; ok {
			return a
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		cache[file] = anchors(string(data))
		return cache[file]
	}
	external := regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	checked := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines, numbers := markdownLines(string(data))
		pattern := mdLink
		if strings.HasSuffix(file, ".html") {
			lines = strings.Split(string(data), "\n")
			numbers = make([]int, len(lines))
			for i := range numbers {
				numbers[i] = i + 1
			}
			pattern = htmlLink
		}
		for i, line := range lines {
			if pattern == mdLink {
				line = codeSpan.ReplaceAllString(line, "")
			}
			for _, m := range pattern.FindAllStringSubmatch(line, -1) {
				target := m[1]
				if target == "" || external.MatchString(target) {
					continue
				}
				checked++
				where := file[len("../"):] + ":" + strconv.Itoa(numbers[i])
				ref, frag, _ := strings.Cut(target, "#")
				dest := file
				if ref != "" {
					dest = path.Join(path.Dir(file), ref)
					if !strings.HasPrefix(dest, "../") || strings.HasPrefix(dest, "../../") {
						t.Errorf("%s: %s leaves the repository", where, target)
						continue
					}
					if _, err := os.Stat(dest); err != nil {
						t.Errorf("%s: %s points at nothing", where, target)
						continue
					}
				}
				if frag != "" && strings.HasSuffix(dest, ".md") && !headings(dest)[strings.ToLower(frag)] {
					t.Errorf("%s: %s names no heading of %s", where, target, dest[len("../"):])
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no relative link found")
	}
}
