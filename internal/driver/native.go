package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

// Native launchers may be scripts with an adjacent node binary. Never use
// the caller's PATH, API keys, home, shell functions or provider overrides.
// Satisfies: S1.9.3, F1.8.
func (c connection) nativeCommand(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, c.Executable, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	// Stop the launcher, its model client and stdio MCP children together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	bin := filepath.Dir(c.Executable)
	if strings.ContainsRune(bin, os.PathListSeparator) {
		return nil, errors.New("connection_invalid")
	}
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "TMPDIR=" + dir, "DO_NOT_TRACK=1"}
	if c.Driver == "claude-code" {
		// On macOS Claude's keychain lookup requires both HOME and USER.
		account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
		if err != nil {
			return nil, errors.New("engine_unavailable")
		}
		cmd.Env = append(cmd.Env,
			"HOME="+account.HomeDir, "USER="+account.Username, "CLAUDE_CONFIG_DIR="+c.ConfigDir,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "ENABLE_TOOL_SEARCH=false",
		)
	} else {
		cmd.Env = append(cmd.Env, "HOME="+dir, "CODEX_HOME="+c.ConfigDir)
	}
	return cmd, nil
}

// Only the fixed instruction and the admitted Process's MCP grant go into
// CLI settings. The entire task (including role, schema and history) uses stdin.
func (t *Task) nativeArgs(dir string) ([]string, error) {
	_, model, _ := strings.Cut(t.Model(), "/")
	m := t.MCP
	if t.profile.Driver == "claude-code" {
		args := []string{
			"-p", "--restricted", "--tools", "", "--strict-mcp-config", "--no-session-persistence",
			"--setting-sources", "", "--permission-mode", "dontAsk",
			"--settings", `{"disableAllHooks":true,"autoMemoryEnabled":false}`,
			"--model", model, "--output-format", "stream-json", "--verbose", "--system-prompt", t.instruction(),
		}
		if len(m.Tools) > 0 {
			cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"manager": map[string]any{"command": m.Executable, "args": m.Args}}})
			args = append(args, "--mcp-config", string(cfg), "--allowedTools")
			for _, tool := range m.Tools {
				args = append(args, "mcp__manager__"+tool)
			}
		}
		return args, nil
	}
	instructions := filepath.Join(dir, "instructions.md")
	if err := os.WriteFile(instructions, []byte(t.instruction()), 0600); err != nil {
		return nil, err
	}
	args := []string{
		"exec", "--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check",
		"--sandbox", "read-only", "--model", model, "--json",
	}
	for _, feature := range []string{"shell_tool", "shell_snapshot", "multi_agent", "plugins", "hooks", "apps", "computer_use", "image_generation", "view_image", "sleep_tool"} {
		args = append(args, "--disable", feature)
	}
	// CLI overrides use TOML. JSON strings and string arrays preserve spaces,
	// quotes and backslashes without invoking a shell or interpolating a path.
	set := func(key string, value any) {
		data, _ := json.Marshal(value)
		args = append(args, "-c", key+"="+string(data))
	}
	set("approval_policy", "never")
	set("web_search", "disabled")
	set("project_doc_max_bytes", 0)
	set("model_instructions_file", instructions)
	if len(m.Tools) > 0 {
		set("mcp_servers.manager.command", m.Executable)
		set("mcp_servers.manager.args", m.Args)
		set("mcp_servers.manager.enabled_tools", m.Tools)
		set("mcp_servers.manager.required", true)
		for _, tool := range m.Tools {
			set("mcp_servers.manager.tools."+tool+".approval_mode", "approve")
		}
	}
	return append(args, "-"), nil
}

func (t *Task) runNative(ctx context.Context, lease *os.File, body []byte, schema *jsonschema.Resolved) (json.RawMessage, error) {
	dir, err := os.MkdirTemp("", "manager-native-")
	if err != nil {
		return nil, errors.New("workspace_failed")
	}
	defer os.RemoveAll(dir)
	args, err := t.nativeArgs(dir)
	if err != nil {
		return nil, errors.New("workspace_failed")
	}
	cmd, err := t.profile.nativeCommand(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	t.Usage.frame(len(t.instruction()) + len(body))
	events := &agentEvents{task: t, pending: make(map[string]string)}
	cmd.Stdin, cmd.Stdout, cmd.ExtraFiles = bytes.NewReader(body), events, []*os.File{lease}
	if cmd.Run() != nil {
		return nil, errors.New("driver_failed")
	}
	return events.result(schema)
}
