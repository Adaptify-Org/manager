// Package hooks is hooks.py: human-side lifecycle hooks, configured only in $FREEHAND_HOME/config.json. Each hook
// gets a JSON event object on stdin; a non-zero exit from pre_bash blocks the command and its stderr (or stdout)
// becomes the refusal reason; the other events are observational and never fail a turn.
package hooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/compaction"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// Events are the hook events (EVENTS).
var Events = []string{"on_session_start", "pre_bash", "post_bash", "post_turn"}

const (
	DefaultTimeoutS = 15.0
	MaxTimeoutS     = 120.0
)

// Spec is one configured hook: {"command": str, "timeout_s": float}.
type Spec struct {
	Command  string
	TimeoutS float64
}

// loadSettings is session.load_settings(): the settings object, or empty when the file cannot be used.
func loadSettings() *jsonx.Object {
	raw, err := os.ReadFile(filepath.Join(auth.Home(), "config.json"))
	if err != nil {
		return jsonx.NewObject()
	}
	data, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		return jsonx.NewObject()
	}
	o, ok := data.(*jsonx.Object)
	if !ok {
		return jsonx.NewObject()
	}
	if v, has := o.Get("compaction"); has {
		if _, err := compaction.Validate(v); err != nil {
			return jsonx.NewObject()
		}
	} else if _, err := compaction.Validate(nil); err != nil {
		return jsonx.NewObject()
	}
	return o
}

// Configured is configured(event): hook specs for event from the user's config.json.
func Configured(event string) []Spec {
	hv, _ := loadSettings().Get("hooks")
	h, ok := hv.(*jsonx.Object)
	if !ok {
		return nil
	}
	ev, _ := h.Get(event)
	var entries []any
	switch x := ev.(type) {
	case string, *jsonx.Object:
		entries = []any{x}
	case []any:
		entries = x
	default:
		return nil
	}
	var out []Spec
	for _, item := range entries {
		switch x := item.(type) {
		case string:
			if c := pyx.Strip(x); c != "" {
				out = append(out, Spec{c, DefaultTimeoutS})
			}
		case *jsonx.Object:
			cv, _ := x.Get("command")
			c, isStr := cv.(string)
			if !isStr || pyx.Strip(c) == "" {
				continue
			}
			t := DefaultTimeoutS
			rawT, has := x.Get("timeout_s")
			if !has {
				rawT = DefaultTimeoutS
			}
			if f, err := pyx.Float(rawT); err == nil {
				// max(1.0, min(float(raw_t), MAX_TIMEOUT_S)), with Python's argument-order rules for NaN.
				m := f
				if MaxTimeoutS < f {
					m = MaxTimeoutS
				}
				t = 1.0
				if m > 1.0 {
					t = m
				}
			}
			out = append(out, Spec{pyx.Strip(c), t})
		}
	}
	return out
}

// hookReason is _hook_reason: stderr if it has anything, else stdout (at most 64 KiB each), at most 1000 characters.
func hookReason(stderr, stdout *os.File) string {
	for _, f := range []*os.File{stderr, stdout} {
		buf := make([]byte, 64*1024)
		n, _ := f.ReadAt(buf, 0)
		text := pyx.Strip(pyx.DecodeReplace(buf[:n]))
		if text != "" {
			rs := pyx.DecodeCodePoints(text)
			if len(rs) > 1000 {
				rs = rs[:1000]
			}
			return pyx.EncodeCodePoints(rs)
		}
	}
	return ""
}

// RunEvent is run_event: run all configured hooks for event. When blocking, the first non-zero exit returns its
// reason (ok=true). cwd "" means the current directory.
func RunEvent(event string, payload *jsonx.Object, cwd string, blocking bool) (string, bool) {
	specs := Configured(event)
	if len(specs) == 0 {
		return "", false
	}
	ev := jsonx.NewObject()
	ev.Set("event", event)
	payload.Each(func(k string, v any) bool { ev.Set(k, v); return true })
	body := jsonx.MustMarshal(ev, jsonx.NoASCII) + "\n"
	dir := ""
	if st, err := os.Stat(cwd); cwd != "" && err == nil && st.IsDir() {
		dir = cwd
	}
	for _, spec := range specs {
		reason, rc, res := runOne(spec, body, dir, blocking)
		switch res {
		case "timeout":
			if blocking {
				return "hook timed out after " + strconv.FormatFloat(spec.TimeoutS, 'g', 6, 64) + "s", true
			}
			continue
		case "oserror":
			if blocking {
				return "hook could not run (" + reason + ")", true
			}
			continue
		}
		if blocking && rc != 0 {
			if reason == "" {
				reason = "hook exited with status " + strconv.Itoa(rc)
			}
			return reason, true
		}
	}
	return "", false
}

// runOne runs one hook with temp files for stdio (a background process the hook started cannot hold it open).
func runOne(spec Spec, body, dir string, blocking bool) (reason string, rc int, res string) {
	tmp := func() *os.File {
		f, err := os.CreateTemp("", "hook")
		if err != nil {
			return nil
		}
		_ = os.Remove(f.Name())
		return f
	}
	stdin, stdout, stderr := tmp(), tmp(), tmp()
	if stdin == nil || stdout == nil || stderr == nil {
		return "temp file", 0, "oserror"
	}
	defer stdin.Close()
	defer stdout.Close()
	defer stderr.Close()
	_, _ = stdin.WriteString(body)
	_, _ = stdin.Seek(0, 0)
	c := exec.Command("/bin/sh", "-c", spec.Command)
	c.Stdin, c.Stdout, c.Stderr = stdin, stdout, stderr
	c.Dir = dir
	if err := c.Start(); err != nil {
		return err.Error(), 0, "oserror"
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(time.Duration(spec.TimeoutS * float64(time.Second)))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		_ = c.Process.Kill()
		<-done
		return "", 0, "timeout"
	}
	rc = c.ProcessState.ExitCode()
	if ws, ok := c.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		rc = -int(ws.Signal()) // Python's returncode for a signal
	}
	if blocking && rc != 0 {
		reason = hookReason(stderr, stdout)
	}
	return reason, rc, ""
}

// Attach is attach(): the pre_bash and post_bash callbacks for a session, after running on_session_start.
func Attach(sessionDir, cwd string) (pre func(cmd string) string, post func(cmd string, rc int, dur float64)) {
	sid := filepath.Base(sessionDir)
	pre = func(command string) string {
		r, _ := RunEvent("pre_bash", jsonx.Obj("session", sid, "cwd", cwd, "command", command), cwd, true)
		return r
	}
	post = func(command string, rc int, dur float64) {
		RunEvent("post_bash", jsonx.Obj("session", sid, "cwd", cwd, "command", command, "exit_code", int64(rc),
			"duration_s", round3(dur)), cwd, false)
	}
	RunEvent("on_session_start", jsonx.Obj("session", sid, "cwd", cwd), cwd, false)
	return pre, post
}

func round3(x float64) float64 {
	v, err := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 3, 64), 64)
	if err != nil {
		return x
	}
	return v
}
