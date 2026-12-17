// Package bashtool ports the bash tool of freehand/runtime/agent.py (Agent.tool_bash and truncate_middle): run
// `bash -lc CMD` in its own session with stdout+stderr going straight to a file, kill the whole process group on
// timeout, then read the output back (4 MB cap, utf-8 errors="replace") and format the tool result.
//
// The loop owns everything that touches Agent state (tools_gate, journal, meta counters, cancel flags); it plugs in
// through the hooks in Params.
package bashtool

import (
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
	"github.com/SARTHAK2511/GoHand/internal/shellenv"
)

// TruncateMiddle is truncate_middle(text, limit, full_path); fullPath "" is Python's None/falsy. Lengths are in code points.
func TruncateMiddle(text string, limit int64, fullPath string) string {
	rs := pyx.DecodeCodePoints(text)
	n := int64(len(rs))
	if limit <= 0 || n <= limit {
		return text
	}
	head := limit / 2
	tail := limit - head
	removed := n - head - tail
	where := ""
	if fullPath != "" {
		where = "; full output: " + fullPath
	}
	return pyx.EncodeCodePoints(rs[:head]) + fmt.Sprintf("\n…[%d chars truncated%s]…\n", removed, where) + pyx.EncodeCodePoints(rs[n-tail:])
}

func head200(s string) string {
	rs := pyx.DecodeCodePoints(s)
	if len(rs) > 200 {
		rs = rs[:200]
	}
	return pyx.EncodeCodePoints(rs)
}

// ResolveTimeout reproduces the timeout handling at the top of tool_bash. arg is args.get("timeout_s") (nil when
// absent or null), cfgDefault is cfg.get("bash_timeout_s"). A non-empty msg is the tool result to return (the command
// is not run). A non-nil err is an uncaught Python exception (OverflowError for inf or a huge int).
func ResolveTimeout(arg, cfgDefault any) (secs int64, msg string, err error) {
	raw := arg
	if raw == nil {
		if pyx.Truthy(cfgDefault) {
			raw = cfgDefault
		} else {
			raw = int64(120)
		}
	}
	f, ferr := pyx.Float(raw)
	var n *big.Int
	if ferr == nil {
		n, ferr = pyx.IntOfFloat(f)
	}
	if ferr != nil {
		if pe, ok := ferr.(*pyx.Error); ok && pe.Type == "OverflowError" {
			return 0, "", ferr
		}
		d, _ := jsonx.Dumps(raw)
		return 0, fmt.Sprintf("bash: timeout_s must be a number of seconds, got %s; the command was not run", head200(d)), nil
	}
	if n.Cmp(big.NewInt(1)) < 0 || n.Cmp(big.NewInt(86400)) > 0 {
		return 0, fmt.Sprintf("bash: timeout_s must be between 1 and 86400 seconds, got %s; the command was not run", n.String()), nil
	}
	return n.Int64(), "", nil
}

// ReadOutput reads the command's output file: all of it up to 4,000,000 bytes, else the first and last 2,000,000
// bytes around an "omitted" marker naming the file.
func ReadOutput(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	readN := func(n int64) ([]byte, error) {
		b := make([]byte, 0, n)
		buf := make([]byte, 1<<16)
		for int64(len(b)) < n {
			want := int64(len(buf))
			if n-int64(len(b)) < want {
				want = n - int64(len(b))
			}
			k, err := f.Read(buf[:want])
			b = append(b, buf[:k]...)
			if err != nil {
				break
			}
		}
		return b, nil
	}
	if size <= 4_000_000 {
		return readN(size)
	}
	raw, _ := readN(2_000_000)
	raw = append(raw, []byte(fmt.Sprintf("\n…[%d bytes omitted here; full output: %s]…\n", size-4_000_000, path))...)
	if _, err := f.Seek(size-2_000_000, 0); err != nil {
		return nil, err
	}
	tail, _ := readN(2_000_000)
	return append(raw, tail...), nil
}

// Proc is a started command. Kill is safe from any goroutine.
type Proc struct {
	cmd  *exec.Cmd
	file *os.File
	done chan struct{}
	rc   int
}

// Pid is the process (and process group, and session) id.
func (p *Proc) Pid() int { return p.cmd.Process.Pid }

// Kill sends SIGKILL to the whole process group, ignoring "no such process" and permission errors.
func (p *Proc) Kill() { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }

// Start writes the "$ cmd" header into outFile (truncating it) and starts `shell -lc cmd` in a new session with
// stdin from /dev/null and stdout and stderr both the output file (an *os.File, so no pipe has to drain and a
// `nohup ... &` child cannot hold Wait open).
func Start(shell, cmd, cwd, outFile string, env map[string]string) (*Proc, error) {
	f, err := os.OpenFile(outFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString("$ " + cmd + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	if strings.IndexByte(cmd, 0) >= 0 { // subprocess.Popen refuses an argument with a NUL byte, after the output file was begun
		f.Close()
		return nil, &pyx.Error{Type: "ValueError", Msg: "embedded null byte"}
	}
	c := exec.Command(shell, "-lc", cmd)
	c.Dir = cwd
	c.Stdin = nil
	c.Stdout = f
	c.Stderr = f
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Env = orderedEnv(env)
	if c.Env == nil {
		c.Env = []string{}
	}
	if err := c.Start(); err != nil {
		f.Close()
		return nil, err
	}
	p := &Proc{cmd: c, file: f, done: make(chan struct{})}
	go func() {
		_ = c.Wait()
		if ws, ok := c.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			p.rc = -int(ws.Signal())
		} else {
			p.rc = c.ProcessState.ExitCode()
		}
		close(p.done)
	}()
	return p, nil
}

// Wait waits up to timeout for the shell itself (not for background children). On timeout it kills the group and
// reports killed=true. rc is Python's returncode: the exit status, or minus the signal number.
func (p *Proc) Wait(timeout time.Duration) (rc int, killed bool) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-p.done:
	case <-t.C:
		killed = true
		p.Kill()
		<-p.done
	}
	p.file.Close()
	return p.rc, killed
}

// Params is one bash call. Hooks are optional.
type Params struct {
	Args    *jsonx.Object // the tool call arguments (command, timeout_s)
	Cfg     *jsonx.Object // config.json (bash_timeout_s, workdir, tool_output_max_chars, shell_environment_policy)
	OutFile string        // out_path(k)
	Session string        // FREEHAND_SESSION value (str(self.h))
	Environ map[string]string
	Shell   string // "" = bash, else sh, else "bash" from PATH

	PreHook func(cmd string) string // non-empty return blocks the command
	// OnStart runs right after the process starts (register it for cancel); returning true means cancel was already
	// requested and the group is killed immediately.
	OnStart   func(p *Proc) (cancelled bool)
	OnExit    func()       // after Wait, before AfterWait (clears the registered proc)
	AfterWait func() error // Agent._check_cancel: a non-nil error aborts before the output is read
	PostHook  func(cmd string, rc int, dur float64)
}

// Outcome of Run. Early means Result is a refusal/blocked message and nothing ran.
type Outcome struct {
	Early     bool
	Result    string
	Exit      int
	Killed    bool
	DurationS float64 // unrounded; the journal uses round(dur, 1)
	Chars     int     // len(text) in code points, before truncation
	Timeout   int64
}

func which(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// Run is Agent.tool_bash minus the loop-owned parts (gate wait, journal, meta counter).
func Run(p Params) (*Outcome, error) {
	var cmd string
	if v, ok := p.Args.Get("command"); ok && pyx.Truthy(v) {
		cmd = pyx.Str(v)
	}
	var arg, cfgT any
	if v, ok := p.Args.Get("timeout_s"); ok {
		arg = v
	}
	if v, ok := p.Cfg.Get("bash_timeout_s"); ok {
		cfgT = v
	}
	timeout, msg, err := ResolveTimeout(arg, cfgT)
	if err != nil {
		return nil, err
	}
	if msg != "" {
		return &Outcome{Early: true, Result: msg}, nil
	}
	cwd := "/app"
	if v, ok := p.Cfg.Get("workdir"); ok && pyx.Truthy(v) {
		cwd = pyx.Str(v)
	}
	if err := pyx.MkdirParents(cwd); err != nil {
		return nil, err
	}
	var policy any
	if v, ok := p.Cfg.Get("shell_environment_policy"); ok {
		policy = v
	}
	env, err := shellenv.FilterEnv(p.Environ, policy)
	if err != nil {
		return nil, err
	}
	env["FREEHAND_SESSION"] = p.Session
	if p.PreHook != nil {
		if b := p.PreHook(cmd); b != "" {
			return &Outcome{Early: true, Result: "bash: blocked by hook: " + b}, nil
		}
	}
	limit := int64(40000)
	if v, ok := p.Cfg.Get("tool_output_max_chars"); ok && pyx.Truthy(v) {
		n, err := pyx.Int(v)
		if err != nil {
			return nil, err
		}
		limit = pyx.ClampInt64(n)
	}
	t1 := time.Now()
	shell := p.Shell
	if shell == "" {
		if shell = which("bash"); shell == "" {
			if shell = which("sh"); shell == "" {
				shell = "bash"
			}
		}
	}
	proc, err := Start(shell, cmd, cwd, p.OutFile, env)
	if err != nil {
		return nil, err
	}
	if p.OnStart != nil && p.OnStart(proc) {
		proc.Kill()
	}
	rc, killed := proc.Wait(time.Duration(timeout) * time.Second)
	if p.OnExit != nil {
		p.OnExit()
	}
	if p.AfterWait != nil {
		if err := p.AfterWait(); err != nil {
			return nil, err
		}
	}
	dur := time.Since(t1).Seconds()
	if p.PostHook != nil {
		p.PostHook(cmd, rc, dur)
	}
	raw, err := ReadOutput(p.OutFile)
	if err != nil {
		return nil, err
	}
	text := pyx.DecodeReplace(raw)
	text = strings.TrimPrefix(text, "$ "+cmd+"\n")
	shown := TruncateMiddle(text, limit, p.OutFile)
	tail := fmt.Sprintf("[exit %d, %.1fs]", rc, dur)
	if killed {
		tail = fmt.Sprintf("[killed after %ds timeout]", timeout)
	}
	res := tail
	if pyx.Strip(shown) != "" {
		res = strings.TrimRight(shown, "\n") + "\n" + tail
	}
	return &Outcome{Result: res, Exit: rc, Killed: killed, DurationS: dur, Chars: utf8.RuneCountInString(text), Timeout: timeout}, nil
}

// Abs is a helper for callers that need the output file absolute (Python str(Path) of the session-relative path).
func Abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

// orderedEnv lists env as the child sees it. Python passes a dict that began as os.environ: the parent's variables
// keep the parent's order (first position of a duplicate), anything added (shell_environment_policy "set",
// FREEHAND_SESSION) follows; a Go map has no order, so the added ones are sorted with FREEHAND_SESSION last.
func orderedEnv(env map[string]string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		if v, in := env[k]; in {
			out = append(out, k+"="+v)
		}
	}
	var rest []string
	for k := range env {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if (rest[i] == "FREEHAND_SESSION") != (rest[j] == "FREEHAND_SESSION") {
			return rest[j] == "FREEHAND_SESSION"
		}
		return rest[i] < rest[j]
	})
	for _, k := range rest {
		out = append(out, k+"="+env[k])
	}
	return out
}
