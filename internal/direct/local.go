package direct

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func (c *conversation) local(ctx context.Context, cwd string, in io.Reader, out io.Writer) error {
	// Never create, replace or remove a transcript in the user's working tree.
	var dir, transcript string
	if c.Boundaries.AllowCompact {
		var err error
		dir, err = os.MkdirTemp("", "manager-context-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		transcript = filepath.Join(dir, "transcript.json")
	}
	c.live = true
	c.cwd = cwd
	if c.terminal != nil {
		c.undo = &undoLog{}
	}
	if c.engine != nil {
		c.skills = discoverSkills(cwd)
	}
	if c.engine != nil && c.engine.state.Items == "" {
		c.engine.state.Instructions = projectInstructions(cwd) + skillCatalog(c.skills)
	}
	c.Boundaries.MaxToolCalls = math.MaxInt
	c.attachShell(dir, "$MANAGER_TRANSCRIPT", fmt.Sprintf("Local Bash as the current user, starting in %q on each call. Real files and network; edits take effect immediately. Commands time out after 120 seconds.", cwd), func(ctx context.Context, script string) (string, error) {
		run := func() (string, error) { return localCommand(ctx, cwd, transcript, script) }
		if c.undo != nil {
			return c.undo.wrap(cwd, run)
		}
		return run()
	})
	return c.chat(ctx, in, out)
}

// Bound the observation, not the command's output pipe. A full buffer must
// not cause a SIGPIPE or hide a nonzero exit from the model.
type commandOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (w *commandOutput) Write(p []byte) (int, error) {
	const limit = 64 << 10
	n := len(p)
	if n > limit-w.buf.Len() {
		w.truncated = true
		p = p[:limit-w.buf.Len()]
	}
	w.buf.Write(p)
	return n, nil
}

// Adapted from GoHand internal/bashtool.Start and Proc.Kill (MIT; see
// packaging/THIRD_PARTY_NOTICES). No login scripts or inherited API keys.
// This is ordinary user execution, not a credential or filesystem sandbox.
func localCommand(parent context.Context, cwd, transcript, script string) (string, error) {
	if strings.TrimSpace(script) == "" || strings.IndexByte(script, 0) >= 0 {
		return "", errors.New("invalid shell command")
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", "--noprofile", "--norc", "-c", script)
	cmd.Dir = cwd
	cmd.Env = []string{"TERM=dumb", "PWD=" + cwd}
	for _, name := range []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_CTYPE", "LC_ALL", "TMPDIR", "SHELL"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	if transcript != "" {
		cmd.Env = append(cmd.Env, "MANAGER_TRANSCRIPT="+transcript)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var output commandOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if parent.Err() != nil {
		return "", parent.Err()
	}
	status := ""
	if ctx.Err() != nil {
		status = "timeout=120s"
	} else {
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
			return "", err
		}
		status = fmt.Sprintf("exit=%d", cmd.ProcessState.ExitCode())
	}
	result := status + "\n" + strings.ToValidUTF8(output.buf.String(), "�")
	if output.truncated || errors.Is(err, exec.ErrWaitDelay) {
		result += "\n[output truncated]"
	}
	return result, nil
}
