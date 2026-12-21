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

const defaultShellSeconds = 120

// A host limit above this applies only on request. An unattended run otherwise
// loses the whole limit to one stuck foreground command.
const unrequestedShellSeconds = 300

// A model may request any limit up to the host limit, never beyond it. Keep
// tool timeouts distinct from cancellation of the entire turn.
var errToolTimeout = errors.New("shell command timed out")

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
	logs := new(previewLogs)
	defer logs.close()
	c.live = true
	c.cwd = cwd
	if c.terminal != nil {
		c.undo = &undoLog{}
	}
	if c.engine != nil {
		c.skills = discoverSkills(cwd)
	}
	if c.engine != nil && (c.engine.state.Items == "" || c.engine.state.Imported) {
		c.engine.state.Instructions = projectInstructions(cwd) + skillCatalog(c.skills)
	}
	c.Boundaries.MaxToolCalls = math.MaxInt
	seconds := c.launch.shellTimeout
	if seconds == 0 {
		seconds = defaultShellSeconds
	}
	limit := fmt.Sprintf("Commands time out after %d seconds.", seconds)
	if seconds > unrequestedShellSeconds {
		limit = fmt.Sprintf("Commands time out after %d seconds; a longer one needs timeout_s, up to %d.", unrequestedShellSeconds, seconds)
	}
	c.attachShell(dir, "$MANAGER_TRANSCRIPT", fmt.Sprintf("Local Bash as the current user, starting in %q on each call. Real files and network; edits take effect immediately. %s", cwd, limit), func(ctx context.Context, script string) (string, error) {
		execute := func(inner context.Context) (string, error) {
			return runWithLogs(inner, cwd, transcript, script, seconds, logs)
		}
		run := func() (string, error) {
			if task := c.launch.task; task != nil {
				return task.withFiles(ctx, execute)
			}
			return execute(ctx)
		}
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

func localCommand(parent context.Context, cwd, transcript, script string) (string, error) {
	return localCommandFor(parent, cwd, transcript, script, defaultShellSeconds)
}

// Adapted from GoHand internal/bashtool.Start and Proc.Kill (MIT; see
// packaging/THIRD_PARTY_NOTICES). No login scripts or inherited API keys.
// This is ordinary user execution, not a credential or filesystem sandbox.
func localCommandFor(parent context.Context, cwd, transcript, script string, seconds int) (string, error) {
	return runWithLogs(parent, cwd, transcript, script, seconds, nil)
}

func runWithLogs(parent context.Context, cwd, transcript, script string, seconds int, logs *previewLogs) (string, error) {
	run := func(path string) (string, error) {
		return runLocalShell(parent, cwd, transcript, script, seconds, logs, path)
	}
	if note, ok := parent.Value(deskKey{}).(*string); ok {
		return withDesk(note, run)
	}
	return run("")
}

func runLocalShell(parent context.Context, cwd, transcript, script string, seconds int, logs *previewLogs, deskPath string) (string, error) {
	if strings.TrimSpace(script) == "" || strings.IndexByte(script, 0) >= 0 {
		return "", errors.New("invalid shell command")
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(seconds)*time.Second)
	defer cancel()
	// A literal bash -c script in argv lets pgrep -f / pkill -f match the
	// tool shell itself. Source the script from a pipe instead. Duplicate the
	// pipe before restoring empty stdin for commands that read from it.
	cmd := exec.CommandContext(ctx, "/bin/bash", "--noprofile", "--norc", "-c", "source /dev/fd/3 3<&0 </dev/null")
	cmd.Stdin = strings.NewReader(script)
	cmd.Dir = cwd
	cmd.Env = []string{"TERM=dumb", "PWD=" + cwd}
	for _, name := range []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_CTYPE", "LC_ALL", "TMPDIR", "SHELL"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	if file, ok := parent.Value(taskFilesKey{}).(string); ok {
		cmd.Env = append(cmd.Env, "MANAGER_TASK="+file)
	}
	if file, ok := parent.Value(taskFocusKey{}).(string); ok {
		cmd.Env = append(cmd.Env, "MANAGER_FOCUS="+file)
	}
	if deskPath != "" {
		cmd.Env = append(cmd.Env, "MANAGER_DESK="+deskPath)
	}
	if a, ok := parent.Value(archiveKey{}).(*archiveFile); ok {
		if path := a.path(); path != "" {
			cmd.Env = append(cmd.Env, "MANAGER_ARCHIVE="+path)
		}
	}
	if transcript != "" && parent.Value(noTranscriptKey{}) == nil {
		cmd.Env = append(cmd.Env, "MANAGER_TRANSCRIPT="+transcript, "MANAGER_NOTE="+filepath.Join(filepath.Dir(transcript), "context.txt"))
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var output compactOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	before, valid := memoryKills()
	err := cmd.Run()
	after, known := memoryKills()
	// Only a directly observed process event can add a diagnostic. In particular,
	// timeout cancellation also sends SIGKILL; report the deadline instead.
	obs, _ := parent.Value(shellObservationKey{}).(*shellObservation)
	status := ""
	if errors.Is(context.Cause(parent), errToolTimeout) {
		status = "command timed out"
		if obs != nil {
			obs.requestExpired = true
		}
	} else if parent.Err() != nil {
		return "", parent.Err()
	} else if ctx.Err() != nil {
		status = fmt.Sprintf("timeout=%ds", seconds)
		if obs != nil {
			obs.hostExpired = true
		}
	} else {
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
			return "", err
		}
		status = fmt.Sprintf("exit=%d", cmd.ProcessState.ExitCode())
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); obs != nil && ok && ws.Signaled() {
			obs.signal = ws.Signal()
		}
	}
	result := status + "\n" + logs.commandPreview(&output, script, status)
	if errors.Is(err, exec.ErrWaitDelay) {
		if obs != nil {
			obs.wait, obs.marker = cmd.WaitDelay, len(result)
		}
		result += waitDelayMarker
	}
	return result + memoryNotice(before, valid, after, known), nil
}
