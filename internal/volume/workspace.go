package volume

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// Query describes one inspection. Only the virtual scope goes into history.
// Satisfies: F1.18.
type Query struct {
	Action string `json:"action"`
	Path   string `json:"path"`
	Query  string `json:"query,omitempty"`
}

// Valid rejects unknown actions and unbounded or multi-line search terms.
func (q Query) Valid() bool {
	if !ValidPath(q.Path) {
		return false
	}
	switch q.Action {
	case "list", "git_status":
		return q.Query == ""
	case "search":
		return len(q.Query) <= 256 && strings.TrimSpace(q.Query) != "" &&
			utf8.ValidString(q.Query) && !strings.ContainsAny(q.Query, "\r\n\x00")
	}
	return false
}

func within(name, scope string) bool {
	return scope == "" || name == scope || strings.HasPrefix(name, scope+"/")
}

// Covers recognizes a listed file or a directory containing a listed file.
// It never probes the disk while deciding whether to ask the operator.
func (v Storage) Covers(scope string) bool {
	return v.Valid() && slices.ContainsFunc(v.Files, func(s string) bool { return within(s, scope) })
}

type entry struct {
	Path     string `json:"path"`
	Kind     string `json:"kind,omitempty"`
	Line     int    `json:"line,omitempty"`
	Index    string `json:"index,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

type listing struct {
	Entries   []entry `json:"entries"`
	Truncated bool    `json:"truncated"`
	Skipped   int     `json:"skipped,omitempty"`
}

// One inspection answers at most maxEntries entries and marks the answer
// truncated when there were more, so the agent narrows its path or query.
const maxEntries = 100

// One inspection reads at most inspectFiles files of up to inspectFile
// bytes each into memory, 16 MiB in all. It marks the answer truncated past
// that count and counts a longer file in skipped; read answers such a file
// in parts.
const (
	inspectFiles = 256
	inspectFile  = 64 << 10
)

func (l *listing) add(e entry) {
	if len(l.Entries) == maxEntries {
		l.Truncated = true
		return
	}
	l.Entries = append(l.Entries, e)
}

// Inspect reads only selected names using the same file checks as Read.
// No model-provided string is a shell command, host path or regular expression.
// Satisfies: F1.18.
func (v Storage) Inspect(ctx context.Context, target string, q Query) (string, error) {
	if !q.Valid() || !ValidPath(target) || !within(q.Path, target) {
		return "", unavailable
	}
	scope := strings.TrimPrefix(strings.TrimPrefix(q.Path, target), "/")
	if !v.Covers(scope) || ctx.Err() != nil {
		return "", unavailable
	}
	files := slices.DeleteFunc(slices.Clone(v.Files), func(s string) bool {
		return !within(s, scope)
	})
	slices.Sort(files)
	files = slices.Compact(files)
	result := listing{Entries: []entry{}}
	if len(files) > inspectFiles {
		files, result.Truncated = files[:inspectFiles], true
	}
	var git gitView
	if q.Action == "git_status" {
		var err error
		git, err = v.gitView(ctx, files)
		if err != nil {
			return "", unavailable
		}
	}
	seen := map[string]bool{}
	for _, name := range files {
		if ctx.Err() != nil {
			return "", unavailable
		}
		path := target + "/" + name
		if !ValidPath(path) {
			result.Skipped++
			continue
		}
		data, _, size, err := v.readListed(name, 0, inspectFile)
		if err == nil && size > inspectFile {
			err = unavailable
		}
		text := string(data)
		missing := errors.Is(err, os.ErrNotExist)
		trackedDeletion := missing && q.Action == "git_status" && (git.head[name] != "" || git.index[name] != "")
		if err != nil && !trackedDeletion {
			result.Skipped++
			continue
		}
		switch q.Action {
		case "list":
			child, _, dir := strings.Cut(strings.TrimPrefix(path, q.Path+"/"), "/")
			kind := "file"
			if dir && path != q.Path {
				path, kind = q.Path+"/"+child, "directory"
			}
			if !seen[path] {
				result.add(entry{Path: path, Kind: kind})
				seen[path] = true
			}
		case "search":
			line := 0
			for s := range strings.SplitSeq(text, "\n") {
				line++
				if strings.Contains(s, q.Query) {
					result.add(entry{Path: path, Line: line})
					if len(result.Entries) == maxEntries && result.Truncated {
						break
					}
				}
			}
		case "git_status":
			result.add(git.status(path, name, text, missing))
		}
		if len(result.Entries) == maxEntries && result.Truncated {
			break
		}
	}
	data, err := json.Marshal(result)
	return string(data), err
}
