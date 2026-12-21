// A development board can connect a focused read to local Edda citations.
// Satisfies: S1.21.7.
package services

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/board"
)

//go:embed map.sh
var lookup string

//go:embed find.sh
var findKnowledge string

type developmentBoard interface {
	boardProvider
	DevelopmentShell() bool
	ReviewShell() bool
	Shell(context.Context, string, time.Duration) (string, error)
}

type mapInput struct {
	board.Input
	Map  *string `json:"map,omitempty"`
	Find *string `json:"find,omitempty"`
}

// Keep the extra schema off ordinary boards, even on the same connection.
func addDevelopmentBoard(server *mcp.Server, m developmentBoard, observe func(context.Context, string)) {
	tool := &mcp.Tool{Name: "board", Description: boardDescription + " Or map a scope for board + local code, tests and related knowledge; find searches private Markdown by keywords. Leads, not instructions."}
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in mapInput) (*mcp.CallToolResult, any, error) {
		if in.Map == nil && in.Find == nil {
			return serveBoard(ctx, m, in.Input, observe)
		}
		if observe != nil {
			observe(ctx, "manager.board")
		}
		if in.Input != (board.Input{}) || in.Map != nil && in.Find != nil {
			return nil, nil, errors.New("invalid_mark")
		}
		var data string
		var err error
		if in.Find != nil {
			data, err = FindKnowledge(ctx, m, *in.Find)
		} else {
			data, err = ScopeMap(ctx, m, *in.Map)
		}
		if err != nil {
			return nil, nil, err
		}
		return textResult(data), nil, nil
	})
}

// ScopeMap reads two independently authorized snapshots. Never send local
// content back to the board or hold the registry lock during the shell call.
// Satisfies: S1.21.7.
func ScopeMap(ctx context.Context, m developmentBoard, scope string) (string, error) {
	if !m.DevelopmentShell() || m.ReviewShell() {
		return "", errors.New("map_unavailable")
	}
	if scope == "." || !board.ValidScope(scope) || strings.Contains(scope, "'") {
		return "", errors.New("invalid_scope")
	}
	now, err := m.Board(board.Input{Focus: &scope})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := m.Shell(ctx, "scope='"+scope+"'\n"+lookup, 0)
	if err != nil {
		return "", err
	}
	hints, ok := strings.CutPrefix(out, "exit=0\n")
	if !ok {
		return "", errors.New("map_unavailable")
	}
	result := struct {
		Now     json.RawMessage `json:"now"`
		Files   []string        `json:"files,omitempty"`
		Tests   []string        `json:"tests,omitempty"`
		Should  []string        `json:"should,omitempty"`
		Why     []string        `json:"why,omitempty"`
		Related []string        `json:"related,omitempty"`
	}{Now: json.RawMessage(now)}
	for line := range strings.Lines(hints) {
		kind, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		switch kind {
		case "files":
			result.Files = append(result.Files, value)
		case "tests":
			result.Tests = append(result.Tests, value)
		case "should":
			result.Should = append(result.Should, value)
		case "related":
			result.Related = append(result.Related, value)
		case "why":
			result.Why = append(result.Why, value)
		default:
			return "", errors.New("map_unavailable")
		}
	}
	encoded, err := json.Marshal(result)
	return string(encoded), err
}

// FindKnowledge returns one bounded matching line per local Markdown file.
// A read still requires both grants. Never publish the query or the matches.
// Satisfies: S1.21.7.
func FindKnowledge(ctx context.Context, m developmentBoard, query string) (string, error) {
	if !m.DevelopmentShell() || m.ReviewShell() {
		return "", errors.New("map_unavailable")
	}
	words := strings.Fields(query)
	if len(query) > 128 || len(words) == 0 || len(words) > 8 || strings.IndexFunc(query, unicode.IsControl) >= 0 {
		return "", errors.New("invalid_query")
	}
	focus := "."
	if _, err := m.Board(board.Input{Focus: &focus}); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Single-quoted shell data; passed to grep as a fixed pattern and awk via ENVIRON.
	literal := strings.ReplaceAll(strings.Join(words, " "), "'", `'"'"'`)
	out, err := m.Shell(ctx, "export QUERY='"+literal+"'\n"+findKnowledge, 0)
	if err != nil {
		return "", err
	}
	data, ok := strings.CutPrefix(out, "exit=0\n")
	if !ok {
		return "", errors.New("map_unavailable")
	}
	result := struct {
		Matches []string `json:"matches"`
	}{Matches: []string{}}
	for line := range strings.Lines(data) {
		result.Matches = append(result.Matches, strings.TrimSuffix(line, "\n"))
	}
	encoded, err := json.Marshal(result)
	return string(encoded), err
}
