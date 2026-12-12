package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

const maxOutput = 2 << 20

type limitedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxOutput {
		b.overflow = true
		return 0, errors.New("response_too_large")
	}
	return b.buf.Write(p)
}

// Run a host-selected executable directly, with an empty working directory.
// In particular, do not forward API keys or socket addresses from the caller.
func (c connection) command(ctx context.Context, files []*os.File, stdin io.Reader, path string, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "manager-task-")
	if err != nil {
		return nil, errors.New("workspace_failed")
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"PATH=" + filepath.Dir(path) + ":/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "TMPDIR=" + dir}
	if c.Driver == "codex" {
		cmd.Env = append(cmd.Env, "CODEX_HOME="+c.ConfigDir)
	} else if c.ConfigDir != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+c.ConfigDir)
		if c.Driver == "claude" {
			cmd.Env = append(cmd.Env, "ENABLE_TOOL_SEARCH=false")
		}
	}
	var out limitedOutput
	cmd.Stdin, cmd.Stdout, cmd.ExtraFiles = stdin, &out, files
	if stream, ok := ctx.Value(streamKey{}).(*Stream); ok {
		cmd.Stdout = &progressWriter{output: &out, stream: stream, provider: c.Driver}
	}
	if err := cmd.Run(); err != nil {
		// A provider can report an explicit refusal on stdout and exit 1.
		// Never treat truncated output, a signal or a timeout as a refusal.
		var exit *exec.ExitError
		if ctx.Err() == nil && !out.overflow && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return out.buf.Bytes(), errors.New("driver_failed")
		}
		return nil, errors.New("driver_failed")
	}
	return out.buf.Bytes(), nil
}

// The CLI reads the prompt and system instructions on separate pipes.
func (c connection) claude(ctx context.Context, lease *os.File, id, model, system, prompt string, schema *jsonschema.Resolved, m MCP, usage *Usage) (json.RawMessage, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, errors.New("driver_failed")
	}
	defer r.Close()
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, system)
	}()
	stream, interactive := ctx.Value(streamKey{}).(*Stream)
	args := append(c.claudeAuth(), m.claudeArgs(id)...)
	if interactive {
		if len(m.Tools) == 0 {
			for i, arg := range args {
				if arg == "--output-format" {
					args[i+1] = "stream-json"
				}
			}
			args = append(args, "--verbose")
		}
		if stream.preview {
			args = append(args, "--include-partial-messages")
		}
		stream.session = id
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	usage.frame(len(system) + len(prompt))
	data, err := c.command(ctx, []*os.File{lease, r}, strings.NewReader(prompt), c.Executable, args...)
	if len(m.Tools) > 0 || interactive {
		var result json.RawMessage
		var failure error
		if interactive && stream.preview {
			result, failure = readClaudeStream(data, id, m.Tools, schema, usage, true)
		} else {
			result, failure = claudeStream(data, id, m.Tools, schema, usage)
		}
		if err != nil && failure != quotaRefused {
			return nil, err
		}
		return result, failure
	}
	if claudeQuota(data) {
		return nil, quotaRefused
	}
	var reply struct {
		Error   bool            `json:"is_error"`
		Result  string          `json:"result"`
		Session string          `json:"session_id"`
		Usage   json.RawMessage `json:"usage"`
		Cost    json.RawMessage `json:"total_cost_usd"`
	}
	valid := json.Unmarshal(data, &reply) == nil && (reply.Session == "" || reply.Session == id)
	if valid {
		usage.report("claude", reply.Usage, reply.Cost)
	}
	if err != nil {
		return nil, err
	}
	if !valid || reply.Error || strings.TrimSpace(reply.Result) == "" {
		return nil, errors.New("invalid_response")
	}
	return checkedResult(reply.Result, schema)
}

func checkedResult(text string, schema *jsonschema.Resolved) (json.RawMessage, error) {
	if schema == nil {
		return json.Marshal(text)
	}
	value := json.RawMessage(text)
	var result any
	if json.Unmarshal(value, &result) != nil || schema.Validate(result) != nil {
		return nil, errors.New("invalid_result")
	}
	return value, nil
}
