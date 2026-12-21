// Package copilot is runtime/copilot.py: the standard-library transport to the optional, out-of-process official
// Copilot SDK adapter (a child process speaking one JSON object per line on stdin and stdout), plus the Copilot
// provider's send (providers.Copilot).
package copilot

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// IdleSeconds is copilot.IDLE_SECONDS (a variable so tests can shorten it).
var IdleSeconds = 60.0

// Install is copilot.INSTALL.
const Install = `Install Copilot support with Python 3.11+: uv tool install --python 3.12 "freehand-ai[copilot]".`

// Error is CopilotError.
type Error struct {
	Msg    string
	Status int
}

// NewError is CopilotError(message, status): pass 400 for the default status.
func NewError(msg string, status int) *Error { return &Error{Msg: msg, Status: status} }

func (e *Error) Error() string { return e.Msg }

// Available is available(). The Python also accepts an importable `copilot` module under Python 3.11+; gohand has
// no interpreter of its own, so the adapter interpreter must be named by FREEHAND_COPILOT_PYTHON.
func Available() bool { return os.Getenv("FREEHAND_COPILOT_PYTHON") != "" }

func statusPath() string { return filepath.Join(auth.Home(), "copilot-status.json") }

// CachedStatus is cached_status().
func CachedStatus() *jsonx.Object {
	b, err := os.ReadFile(statusPath())
	if err != nil {
		return jsonx.NewObject()
	}
	v, err := jsonx.Unmarshal(string(b))
	if o, ok := v.(*jsonx.Object); ok && err == nil {
		return o
	}
	return jsonx.NewObject()
}

// Remember is remember(status): display metadata only.
func Remember(status *jsonx.Object) error {
	get := func(k string) any {
		if status == nil {
			return nil
		}
		v, _ := status.Get(k)
		return v
	}
	login := ""
	if v := get("login"); pyx.Truthy(v) {
		login = pyx.Str(v)
	}
	data := jsonx.Obj("authenticated", pyx.Truthy(get("authenticated")), "login", login)
	text, err := jsonx.Dumps(data)
	if err != nil {
		return err
	}
	path := statusPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	temp := strings.TrimSuffix(path, ".json") + "." + itoa(os.Getpid()) + ".0.tmp"
	defer os.Remove(temp)
	if err := os.WriteFile(temp, []byte(text), 0o666); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// Storage is storage(): where the official runtime keeps a device-code sign-in.
func Storage() string { return filepath.Join(auth.Home(), "copilot-sdk") }

// StorageNotice is storage_notice().
func StorageNotice() string {
	return "Freehand runs the official Copilot runtime with its system keychain turned off, so your GitHub sign-in " +
		"is kept in a file under " + Storage() + " instead of the keychain."
}

// Ready is ready().
func Ready() bool {
	if !Available() {
		return false
	}
	if pyx.Truthy(func() any { v, _ := CachedStatus().Get("authenticated"); return v }()) {
		return true
	}
	for _, k := range []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func itoa(n int) string { return pyx.Str(int64(n)) }

// ---- Bridge -------------------------------------------------------------------------------------------------- //

// queue is queue.Queue: unbounded, so the reader never blocks.
type queue struct {
	mu    sync.Mutex
	items []any
	ping  chan struct{}
}

func newQueue() *queue { return &queue{ping: make(chan struct{}, 1)} }

func (q *queue) put(v any) {
	q.mu.Lock()
	q.items = append(q.items, v)
	q.mu.Unlock()
	select {
	case q.ping <- struct{}{}:
	default:
	}
}

func (q *queue) get(timeout time.Duration) (any, bool) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			v := q.items[0]
			q.items = q.items[1:]
			more := len(q.items) > 0
			q.mu.Unlock()
			if more {
				select {
				case q.ping <- struct{}{}:
				default:
				}
			}
			return v, true
		}
		q.mu.Unlock()
		select {
		case <-q.ping:
		case <-t.C:
			return nil, false
		}
	}
}

type identity struct {
	ok         bool
	ino, mtime int64
}

// Bridge is copilot.Bridge.
type Bridge struct {
	lock     sync.Mutex // the request lock
	mu       sync.Mutex // guards the fields below (Python relies on the GIL for these)
	proc     *exec.Cmd
	done     chan struct{} // closed when the process has been reaped
	stdin    io.WriteCloser
	stdout   *os.File
	events   *queue
	identity identity
	idle     *time.Timer
}

var (
	liveMu sync.Mutex
	live   = map[*Bridge]struct{}{}
)

// CloseAll is the atexit hook: close every bridge that is still registered.
func CloseAll() {
	liveMu.Lock()
	var all []*Bridge
	for b := range live {
		all = append(all, b)
	}
	liveMu.Unlock()
	for _, b := range all {
		b.Close()
	}
}

// NewBridge is Bridge.__init__.
func NewBridge() *Bridge { return &Bridge{events: newQueue()} }

func (b *Bridge) running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.proc != nil
}

// exited is `process.poll() is not None`.
func exited(done chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (b *Bridge) cancelIdle() {
	b.mu.Lock()
	t := b.idle
	b.mu.Unlock()
	if t != nil {
		t.Stop()
	}
}

// start is Bridge.start (called with the request lock held).
func (b *Bridge) start() error {
	var id identity
	if st, err := os.Stat(statusPath()); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			id = identity{true, int64(sys.Ino), st.ModTime().UnixNano()}
		}
	}
	b.mu.Lock()
	proc, same := b.proc, b.identity == id
	b.mu.Unlock()
	if proc != nil {
		if !b.exitedLocked() && same {
			return nil
		}
		b.Close()
	}
	b.mu.Lock()
	b.identity = id
	b.mu.Unlock()
	if !Available() {
		return NewError(Install, 400)
	}
	env := []string{}
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		// A Copilot connection must not silently become BYOK or a private HTTP proxy through ambient settings.
		if strings.HasPrefix(key, "COPILOT_PROVIDER") || key == "GITHUB_COPILOT_API_TOKEN" || key == "COPILOT_API_URL" {
			continue
		}
		env = append(env, kv)
	}
	python := os.Getenv("FREEHAND_COPILOT_PYTHON")
	cmd := exec.Command(python, "-u", "-m", "freehand.copilot_bridge")
	cmd.Env = env
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return NewError("Could not start the Copilot SDK adapter. "+Install, 400)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return NewError("Could not start the Copilot SDK adapter. "+Install, 400)
	}
	cmd.Stdout = w
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return NewError("Could not start the Copilot SDK adapter. "+Install, 400)
	}
	w.Close()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	events := newQueue()
	b.mu.Lock()
	b.proc, b.done, b.stdin, b.stdout, b.events = cmd, done, stdin, r, events
	b.mu.Unlock()
	liveMu.Lock()
	live[b] = struct{}{}
	liveMu.Unlock()
	go func() {
		defer events.put(jsonx.Obj("error", "The Copilot adapter stopped. Check its installation. "+Install))
		br := bufio.NewReaderSize(r, 1<<16)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				msg, perr := jsonx.Unmarshal(line)
				if perr != nil {
					events.put(jsonx.Obj("error", "The Copilot adapter sent an invalid response."))
					return
				}
				events.put(msg)
			}
			if err != nil {
				return
			}
		}
	}()
	return nil
}

func (b *Bridge) exitedLocked() bool {
	b.mu.Lock()
	d := b.done
	b.mu.Unlock()
	return d == nil || exited(d)
}

// Request is Bridge.request. notify and check may be nil; an error they return aborts the request (after the
// bridge is closed), like an exception raised in the Python callbacks.
func (b *Bridge) Request(operation string, data *jsonx.Object, timeout float64, notify func(*jsonx.Object) error,
	check func() error) (result any, err error) {
	b.lock.Lock()
	defer b.lock.Unlock()
	b.cancelIdle()
	if err := b.start(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			b.Close()
		}
	}()
	b.mu.Lock()
	stdin, events := b.stdin, b.events
	b.mu.Unlock()
	req := jsonx.Obj("operation", operation)
	if data != nil {
		data.Each(func(k string, v any) bool { req.Set(k, v); return true })
	}
	text, jerr := jsonx.Dumps(req)
	if jerr != nil {
		return nil, jerr
	}
	payload := text + "\n"
	// Large editable transcripts must remain cancellable while the SDK is starting or busy.
	go func() {
		if _, werr := io.WriteString(stdin, payload); werr != nil {
			events.put(jsonx.Obj("error", "Could not send the request to the Copilot adapter."))
		}
	}()
	secs := func(d float64) time.Duration { return time.Duration(d * float64(time.Second)) }
	deadline := time.Now().Add(secs(timeout))
	for {
		if check != nil {
			if err := check(); err != nil {
				return nil, err
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, NewError("Copilot timed out; retry or check your connection.", 408)
		}
		wait := remaining
		if wait > 100*time.Millisecond {
			wait = 100 * time.Millisecond
		}
		raw, ok := events.get(wait)
		if !ok {
			continue
		}
		message, isObj := raw.(*jsonx.Object)
		if !isObj {
			return nil, NewError("The Copilot adapter sent an invalid response.", 400)
		}
		if e, has := message.Get("error"); has {
			status := 400
			if s, _ := message.Get("status"); pyx.Truthy(s) {
				n, ierr := pyx.Int(s)
				if ierr != nil {
					return nil, ierr
				}
				status = int(pyx.ClampInt64(n))
			}
			return nil, NewError(pyx.Str(e), status)
		}
		if res, has := message.Get("result"); has {
			t := time.AfterFunc(secs(IdleSeconds), b.idleClose)
			b.mu.Lock()
			b.idle = t
			b.mu.Unlock()
			return res, nil
		}
		if operation == "call" {
			deadline = time.Now().Add(secs(timeout))
		}
		if notify != nil {
			if err := notify(message); err != nil {
				return nil, err
			}
		}
	}
}

func (b *Bridge) idleClose() {
	if b.lock.TryLock() {
		defer b.lock.Unlock()
		b.Close()
	}
}

// Close is Bridge.close.
func (b *Bridge) Close() {
	b.cancelIdle()
	liveMu.Lock()
	delete(live, b)
	liveMu.Unlock()
	b.mu.Lock()
	proc, done, stdin, stdout := b.proc, b.done, b.stdin, b.stdout
	b.proc, b.done, b.stdin, b.stdout = nil, nil, nil, nil
	b.mu.Unlock()
	if proc == nil {
		return
	}
	if !exited(done) {
		_ = syscall.Kill(-proc.Process.Pid, syscall.SIGKILL)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	if stdin != nil {
		stdin.Close()
	}
	if stdout != nil {
		stdout.Close()
	}
}

// Invoke is invoke(): one operation on a throwaway bridge.
func Invoke(operation string, notify func(*jsonx.Object) error, timeout float64, data *jsonx.Object) (any, error) {
	b := NewBridge()
	defer b.Close()
	result, err := b.Request(operation, data, timeout, notify, nil)
	if err != nil {
		return nil, err
	}
	switch operation {
	case "login", "status", "logout":
		o, _ := result.(*jsonx.Object)
		if rerr := Remember(o); rerr != nil {
			return nil, rerr
		}
	}
	return result, nil
}
