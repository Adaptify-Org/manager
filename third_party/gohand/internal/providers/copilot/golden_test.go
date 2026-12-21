package copilot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

var envKeys = []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN", "FREEHAND_COPILOT_PYTHON", "FAKE_COPILOT",
	"FAKE_COPILOT_STATE", "FREEHAND_HOME", "OTHER"}

// isolate gives the test its own FREEHAND_HOME and the fake bridge as the adapter interpreter.
func isolate(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed to run the fake bridge")
	}
	for _, k := range envKeys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv("FREEHAND_HOME", home)
	t.Setenv("FREEHAND_COPILOT_PYTHON", filepath.Join(golden.Root(t), "parity", "diff", "fake_copilot_bridge.py"))
	t.Setenv("FAKE_COPILOT_STATE", filepath.Join(dir, "state.json"))
	return home
}

func dump(t *testing.T, v any) string {
	t.Helper()
	s, err := jsonx.Dumps(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func clean(s, home string) string { return strings.ReplaceAll(s, home, "<HOME>") }

func get(o *jsonx.Object, k string) any { v, _ := o.Get(k); return v }

func TestGolden(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "copilot") {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			home := isolate(t)
			want := dump(t, c.Want)
			var got any
			switch c.Fn {
			case "error":
				status := 400
				if c.Args[1] != nil {
					status = int(c.Args[1].(int64))
				}
				e := NewError(c.Args[0].(string), status)
				got = []any{e.Error(), int64(e.Status)}
			case "paths":
				got = jsonx.Obj("storage_notice", clean(StorageNotice(), home), "storage", clean(Storage(), home))
			case "cached_status":
				if c.Args[0] != nil {
					writeStatus(t, home, c.Args[0].(string))
				}
				got = CachedStatus()
			case "ready":
				if c.Args[1] != nil {
					writeStatus(t, home, c.Args[1].(string))
				}
				c.Args[0].(*jsonx.Object).Each(func(k string, v any) bool { t.Setenv(k, v.(string)); return true })
				got = Ready()
			case "remember":
				if err := Remember(c.Args[0].(*jsonx.Object)); err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(home, "copilot-status.json"))
				if err != nil {
					t.Fatal(err)
				}
				ents, _ := os.ReadDir(home)
				left := []any{}
				for _, e := range ents {
					left = append(left, e.Name())
				}
				got = jsonx.Obj("file", string(b), "cached", CachedStatus(), "leftover", left)
			case "bridge":
				got = runBridge(t, c.Args[0].(*jsonx.Object), c.Args[1].([]any))
			case "invoke":
				got = runInvoke(t, home, c.Args[0].(*jsonx.Object), c.Args[1].(string))
			default:
				t.Fatalf("unknown fn %q", c.Fn)
			}
			if g := dump(t, got); g != want {
				t.Fatalf("got  %s\nwant %s", g, want)
			}
			n++
		})
	}
}

func writeStatus(t *testing.T, home, text string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "copilot-status.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runBridge(t *testing.T, script *jsonx.Object, requests []any) any {
	t.Helper()
	t.Setenv("FAKE_COPILOT", dump(t, script))
	hasSleep := false
	if calls, ok := get(script, "calls").([]any); ok {
		for _, c := range calls {
			if _, has := c.(*jsonx.Object).Get("sleep"); has {
				hasSleep = true
			}
		}
	}
	b := NewBridge()
	defer b.Close()
	out := []any{}
	for _, r := range requests {
		req := r.([]any)
		timeout := float64(req[2].(int64))
		if hasSleep {
			timeout = 0.6
		}
		data, _ := req[1].(*jsonx.Object)
		events := []any{}
		res, err := b.Request(req[0].(string), data, timeout, func(m *jsonx.Object) error { events = append(events, m); return nil }, nil)
		if err != nil {
			e, ok := err.(*Error)
			if !ok {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			out = append(out, jsonx.Obj("error", e.Msg, "status", int64(e.Status), "events", events))
			continue
		}
		out = append(out, jsonx.Obj("result", res, "events", events))
	}
	return out
}

func runInvoke(t *testing.T, home string, script *jsonx.Object, op string) any {
	t.Helper()
	t.Setenv("FAKE_COPILOT", dump(t, script))
	out := jsonx.NewObject()
	res, err := Invoke(op, nil, 3, jsonx.Obj("k", int64(1)))
	if err != nil {
		e := err.(*Error)
		out.Set("error", e.Msg).Set("status", int64(e.Status))
	} else {
		out.Set("result", res)
	}
	if b, rerr := os.ReadFile(filepath.Join(home, "copilot-status.json")); rerr == nil {
		out.Set("status_file", string(b))
	} else {
		out.Set("status_file", nil)
	}
	return out
}

func TestUnavailableAndStartFailure(t *testing.T) {
	isolate(t)
	os.Unsetenv("FREEHAND_COPILOT_PYTHON")
	b := NewBridge()
	defer b.Close()
	_, err := b.Request("call", nil, 1, nil, nil)
	if e, ok := err.(*Error); !ok || e.Msg != Install || e.Status != 400 {
		t.Fatalf("got %v", err)
	}
	t.Setenv("FREEHAND_COPILOT_PYTHON", "/nonexistent/python3")
	_, err = b.Request("call", nil, 1, nil, nil)
	if e, ok := err.(*Error); !ok || e.Msg != "Could not start the Copilot SDK adapter. "+Install {
		t.Fatalf("got %v", err)
	}
}

func TestIdleCloseKillsBridgeAndRestartsOnNextRequest(t *testing.T) {
	isolate(t)
	t.Setenv("FAKE_COPILOT", `{"calls":[{"result":{"a":1}},{"result":{"a":2}}]}`)
	old := IdleSeconds
	IdleSeconds = 0.2
	defer func() { IdleSeconds = old }()
	b := NewBridge()
	defer b.Close()
	if _, err := b.Request("call", nil, 3, nil, nil); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	pid := b.proc.Process.Pid
	b.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for b.running() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if b.running() {
		t.Fatal("idle timer did not close the bridge")
	}
	// the process is signalled first and reaped a moment later: wait for it to be gone
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline.Add(3*time.Second)) {
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatal("bridge process still alive after idle close")
	}
	res, err := b.Request("call", nil, 3, nil, nil)
	if err != nil || dump(t, res) != `{"a": 2}` {
		t.Fatalf("got %v %v", res, err)
	}
}

func TestIdleCloseSkippedWhileRequestHoldsLock(t *testing.T) {
	isolate(t)
	t.Setenv("FAKE_COPILOT", `{"calls":[{"result":{}}]}`)
	b := NewBridge()
	defer b.Close()
	if _, err := b.Request("call", nil, 3, nil, nil); err != nil {
		t.Fatal(err)
	}
	b.lock.Lock()
	b.idleClose()
	b.lock.Unlock()
	if !b.running() {
		t.Fatal("idle close ran while the lock was held")
	}
}

func TestIdentityChangeRestartsBridge(t *testing.T) {
	home := isolate(t)
	t.Setenv("FAKE_COPILOT", `{"calls":[{"result":1},{"result":2}]}`)
	b := NewBridge()
	defer b.Close()
	if _, err := b.Request("call", nil, 3, nil, nil); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	first := b.proc
	b.mu.Unlock()
	if err := Remember(jsonx.Obj("authenticated", true)); err != nil {
		t.Fatal(err)
	}
	_ = home
	if _, err := b.Request("call", nil, 3, nil, nil); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	second := b.proc
	b.mu.Unlock()
	if first == second {
		t.Fatal("a changed copilot-status.json should restart the adapter")
	}
}

func TestCommandLogoutAndStatus(t *testing.T) {
	home := isolate(t)
	t.Setenv("FAKE_COPILOT", `{"calls":[{"result":{"authenticated":true,"login":"octo"}}]}`)
	var out, errw strings.Builder
	if rc := Command([]string{"logout"}, os.Stdin, &out, &errw); rc != 0 || !strings.Contains(out.String(), "Another credential source remains active") {
		t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errw.String())
	}
	if b, _ := os.ReadFile(filepath.Join(home, "copilot-status.json")); string(b) != `{"authenticated": true, "login": "octo"}` {
		t.Fatalf("status file %q", b)
	}
	if rc := Command([]string{"status"}, os.Stdin, &out, &errw); rc != 0 {
		t.Fatalf("status rc=%d", rc)
	}
	if rc := Command(nil, os.Stdin, &out, &errw); rc != 2 {
		t.Fatalf("usage rc=%d", rc)
	}
}
