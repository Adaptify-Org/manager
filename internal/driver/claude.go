package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Claude Code invokes its own helper. The host file contains only a
// validated Keychain service name. Manager never reads the key itself.
func (c connection) claudeAuth() []string {
	if c.Keychain == "" {
		return nil
	}
	settings, _ := json.Marshal(map[string]string{
		"apiKeyHelper": "/usr/bin/security find-generic-password -s " + c.Keychain + " -w",
	})
	return []string{"--bare", "--settings", string(settings)}
}

func (m MCP) claudeArgs(id string) []string {
	turns, format, config := "1", "json", `{"mcpServers":{}}`
	if len(m.Tools) > 0 {
		turns, format = "4", "stream-json"
		data, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"manager": map[string]any{
			"command": m.Executable, "args": m.Args,
		}}})
		config = string(data)
	}
	args := []string{"-p", "--max-turns", turns, "--tools", "", "--disable-slash-commands",
		"--strict-mcp-config", "--mcp-config", config, "--setting-sources", "",
		"--no-session-persistence", "--session-id", id, "--output-format", format,
		"--system-prompt-file", "/dev/fd/4"}
	if len(m.Tools) > 0 {
		args = append(args, "--verbose", "--permission-mode", "dontAsk", "--allowedTools")
		for _, tool := range m.Tools {
			args = append(args, "mcp__manager__"+tool)
		}
	}
	return args
}

// Check the session and correlate every tool use with its result. Do not
// retry a quota refusal after any assistant output or tool activity.
func claudeStream(data []byte, id string, tools []string, schema *jsonschema.Resolved, usage *Usage) (json.RawMessage, error) {
	return readClaudeStream(data, id, tools, schema, usage, false)
}

func readClaudeStream(data []byte, id string, tools []string, schema *jsonschema.Resolved, usage *Usage, partial bool) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	invalid := errors.New("invalid_response")
	pending := map[string]bool{}
	var answer string
	var used, finished, quota bool
	for {
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if err == io.EOF {
			break
		}
		var event struct {
			Type    string          `json:"type"`
			Subtype string          `json:"subtype"`
			Session string          `json:"session_id"`
			Error   bool            `json:"is_error"`
			Result  string          `json:"result"`
			Usage   json.RawMessage `json:"usage"`
			Cost    json.RawMessage `json:"total_cost_usd"`
			Message struct {
				Content []struct {
					Type   string `json:"type"`
					Name   string `json:"name"`
					ID     string `json:"id"`
					CallID string `json:"tool_use_id"`
					Error  bool   `json:"is_error"`
				} `json:"content"`
			} `json:"message"`
		}
		if err != nil || finished || json.Unmarshal(raw, &event) != nil || (event.Session != "" && event.Session != id) {
			return nil, invalid
		}
		switch event.Type {
		case "system", "rate_limit_event":
		case "stream_event":
			if !partial || event.Session != id {
				return nil, invalid
			}
			// Partial output counts as activity, never retry it for quota.
			used = true
		case "assistant", "user":
			used = true
			for _, block := range event.Message.Content {
				switch block.Type {
				case "tool_use":
					tool, ok := strings.CutPrefix(block.Name, "mcp__manager__")
					if event.Type != "assistant" || !ok || !slices.Contains(tools, tool) {
						return nil, errors.New("unexpected_tool")
					}
					if block.ID == "" || pending[block.ID] {
						return nil, invalid
					}
					pending[block.ID] = true
					usage.call(tool)
				case "tool_result":
					if event.Type != "user" || !pending[block.CallID] {
						return nil, invalid
					}
					if block.Error {
						return nil, errors.New("tool_failed")
					}
					delete(pending, block.CallID)
				case "text", "thinking", "redacted_thinking":
				default:
					return nil, errors.New("unexpected_tool")
				}
			}
		case "result":
			if event.Session != id || len(pending) > 0 {
				return nil, invalid
			}
			finished = true
			if !used && claudeQuota(raw) {
				quota = true
				continue
			}
			usage.report("claude", event.Usage, event.Cost)
			if event.Error || event.Subtype != "success" || strings.TrimSpace(event.Result) == "" {
				return nil, errors.New("driver_failed")
			}
			answer = event.Result
		default:
			return nil, invalid
		}
	}
	if !finished {
		return nil, invalid
	}
	if quota {
		return nil, quotaRefused
	}
	return checkedResult(answer, schema)
}
