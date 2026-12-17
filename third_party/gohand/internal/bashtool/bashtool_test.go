package bashtool

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

func isErr(want any) bool {
	o, ok := want.(*jsonx.Object)
	if !ok {
		return false
	}
	_, e := o.Get("error")
	return e
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	}
	panic(fmt.Sprintf("not int: %T", v))
}

var durRe = regexp.MustCompile(`\[exit (-?\d+), \d+\.\ds\]`)

func environ() map[string]string {
	m := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestGolden(t *testing.T) {
	counts := map[string]int{}
	for _, c := range golden.Load(t, "bashtool") {
		counts[c.Fn]++
		switch c.Fn {
		case "truncate_middle":
			path := ""
			if s, ok := c.Args[2].(string); ok {
				path = s
			}
			if got := TruncateMiddle(c.Args[0].(string), toInt(c.Args[1]), path); got != c.Want.(string) {
				t.Fatalf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "decode_replace":
			b, _ := hex.DecodeString(c.Args[0].(string))
			if got := pyx.DecodeReplace(b); got != c.Want.(string) {
				t.Fatalf("%s: %x got %q want %q", c.Name, b, got, c.Want)
			}
		case "tool_bash":
			tmp := t.TempDir()
			wd := filepath.Join(tmp, "wd")
			cfg := jsonx.NewObject()
			c.Args[1].(*jsonx.Object).Each(func(k string, v any) bool { cfg.Set(k, v); return true })
			cfg.Set("workdir", wd)
			out, err := Run(Params{Args: c.Args[0].(*jsonx.Object), Cfg: cfg, OutFile: filepath.Join(tmp, "out.txt"),
				Session: filepath.Join(tmp, "sess"), Environ: environ()})
			if isErr(c.Want) {
				if err == nil {
					t.Fatalf("%s: want an error, got %q", c.Name, out.Result)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			got := strings.ReplaceAll(out.Result, filepath.Clean(tmp), "<T>")
			if st, err := os.Stat(filepath.Join(tmp, "out.txt")); err == nil && st.Size() > 4_000_000 {
				got = regexp.MustCompile(`\d+ chars truncated`).ReplaceAllString(got, "N chars truncated")
			}
			got = durRe.ReplaceAllString(got, "[exit $1, D]")
			if runtime.GOOS != "darwin" && strings.Contains(c.Want.(string), "command not found") {
				// vectors were recorded on macOS; bash's error prefix is OS/bash-build specific
				continue
			}
			if got != c.Want.(string) {
				t.Fatalf("%s:\n got %q\nwant %q", c.Name, got, c.Want)
			}
		case "resolve":
		}
	}
	if counts["truncate_middle"] < 300 || counts["decode_replace"] < 2000 || counts["tool_bash"] < 90 {
		t.Fatalf("too few vectors: %v", counts)
	}
}

func run(t *testing.T, cmd string, timeout int, extra ...func(*Params)) *Outcome {
	t.Helper()
	tmp := t.TempDir()
	cfg := jsonx.Obj("workdir", tmp)
	args := jsonx.Obj("command", cmd, "timeout_s", int64(timeout))
	p := Params{Args: args, Cfg: cfg, OutFile: filepath.Join(tmp, "o.txt"), Session: tmp, Environ: environ()}
	for _, f := range extra {
		f(&p)
	}
	o, err := Run(p)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestNohupBackgroundDoesNotBlock(t *testing.T) {
	t0 := time.Now()
	o := run(t, "nohup sleep 20 > /dev/null 2>&1 & echo started; echo $!", 30)
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatalf("blocked %v", d)
	}
	lines := strings.Split(o.Result, "\n")
	if len(lines) < 3 {
		t.Fatal(o.Result)
	}
	pid, err := strconv.Atoi(lines[1])
	if err != nil || pid <= 1 {
		t.Fatal(o.Result)
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if lines[0] != "started" || !strings.HasPrefix(lines[2], "[exit 0,") {
		t.Fatalf("%q", o.Result)
	}

}

func TestTimeoutKillsProcessGroup(t *testing.T) {
	tmp := t.TempDir()
	pidf := filepath.Join(tmp, "pid")
	t0 := time.Now()
	o := run(t, "sleep 60 & echo $! > "+pidf+"; sleep 60", 1)
	if !o.Killed || o.Result != "[killed after 1s timeout]" {
		t.Fatalf("%+v", o)
	}
	if d := time.Since(t0); d > 6*time.Second {
		t.Fatalf("took %v", d)
	}
	b, err := os.ReadFile(pidf)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	fmt.Sscan(string(b), &pid)
	time.Sleep(300 * time.Millisecond)
	if alive(pid) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("background child %d survived the group kill", pid)
	}
}

func TestSignalExitCodes(t *testing.T) {
	for cmd, want := range map[string]int{"kill -9 $$": -9, "kill -TERM $$": -15, "exit 7": 7, "true": 0} {
		if o := run(t, cmd, 10); o.Exit != want {
			t.Fatalf("%s: exit %d want %d", cmd, o.Exit, want)
		}
	}
}

func TestCancelViaOnStart(t *testing.T) {
	t0 := time.Now()
	o := run(t, "sleep 30", 60, func(p *Params) { p.OnStart = func(*Proc) bool { return true } })
	if o.Exit != -9 || time.Since(t0) > 5*time.Second {
		t.Fatalf("%+v", o)
	}
}

func TestKillFromAnotherGoroutine(t *testing.T) {
	t0 := time.Now()
	o := run(t, "sleep 30", 60, func(p *Params) {
		p.OnStart = func(pr *Proc) bool { go func() { time.Sleep(200 * time.Millisecond); pr.Kill() }(); return false }
	})
	if o.Exit != -9 || o.Killed || time.Since(t0) > 5*time.Second {
		t.Fatalf("%+v", o)
	}
}

func TestHooks(t *testing.T) {
	o := run(t, "echo x", 5, func(p *Params) { p.PreHook = func(string) string { return "nope" } })
	if !o.Early || o.Result != "bash: blocked by hook: nope" {
		t.Fatalf("%+v", o)
	}
	var gotRC int
	run(t, "exit 4", 5, func(p *Params) { p.PostHook = func(_ string, rc int, _ float64) { gotRC = rc } })
	if gotRC != 4 {
		t.Fatal(gotRC)
	}
}
