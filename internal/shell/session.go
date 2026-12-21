// Package shell runs Actor commands in a disposable local Docker container.
// Only the operator's private connection selects the client, socket, image
// and whether to save /work for the Actor's next session.
// Satisfies: F1.19, S1.19.1, F1.20, F1.23.
package shell

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"manager/internal/project"
	"manager/internal/services"
)

// Config belongs to a private connection. Never take Docker arguments,
// environment variables or host paths from the model or the team.
type Config struct {
	TerminalKey string   `yaml:"-" json:"-"`
	Terminal    Terminal `yaml:"-" json:"-"`
	Checkout    Checkout `yaml:"-" json:"-"`
	Executable  string   `yaml:"executable"`
	Socket      string   `yaml:"socket"`
	Image       string   `yaml:"image"`
	Persist     bool     `yaml:"persist,omitempty" json:",omitempty"`
	store       string
	review      bool
	// Host runs each command on the operator's own computer, as the
	// operator, where Operator says. Only a host shell grant sets it.
	Host     bool      `yaml:"-" json:"-"`
	Operator *Operator `yaml:"-" json:"-"`
}

var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var unavailable = errors.New("isolated shell unavailable")

// Equal reports whether two configs are the same grant, compared field by
// field as Checkout holds a list.
func (c Config) Equal(o Config) bool {
	same := c.Checkout.Equal(o.Checkout)
	c.Checkout, o.Checkout = Checkout{}, Checkout{}
	return same && reflect.DeepEqual(c, o)
}

// Valid requires Docker unless a development-only shell is bound to a checkout.
func (c Config) Valid() bool {
	if c.Executable == "" && c.Socket == "" && c.Image == "" {
		return c.Persist && c.Terminal == (Terminal{}) && c.Checkout.Valid() && filepath.IsAbs(c.store)
	}
	if c.Terminal != (Terminal{}) && (!c.Terminal.Valid() || !c.Checkout.Equal(Checkout{}) || c.review) {
		return false
	}
	if !filepath.IsAbs(c.Executable) || !filepath.IsAbs(c.Socket) || !imageID.MatchString(c.Image) {
		return false
	}
	bin, err := os.Stat(c.Executable)
	if err != nil || !bin.Mode().IsRegular() || bin.Mode().Perm()&0111 == 0 {
		return false
	}
	socket, err := os.Stat(c.Socket)
	return err == nil && socket.Mode()&os.ModeSocket != 0
}

// Call holds what was chosen for one command: Wait, the time the model
// asked for, and Shown, the most of its output the answer shows, which the
// application sets in the Agentfile. Zero takes the default of each.
type Call struct {
	Wait  time.Duration
	Shown int
}

// Session owns one container for one provider's stdio MCP session. The
// container's main process exits on stdin EOF, including a lost MCP process.
// Commands use separate shells but share the same in-memory working tree.
type Session struct {
	unlimited bool
	// call is the command running now. Run holds mu while it is set.
	call      Call
	clientDir string
	// commands numbers a development session's commands for their files.
	commands int
	// record is the file of the Process this session serves.
	record Record
	// pulls lets the session move a regular copy as it first takes it,
	// proving the copy's content against the candidates in merged.
	pulls  bool
	merged []string
	// behind holds, until Behind takes it, the copy that this session's
	// first command kept behind its branch.
	behind atomic.Pointer[services.Copy]
	// line orders the calls that share this session.
	line turns
	// saved is the size of the last save.
	saved atomic.Int64

	mu             sync.Mutex
	lock           *os.File
	checkout       *os.File
	secondary      *os.File
	parentCheckout *os.File
	extra          Attachment
	alias          string
	config         Config
	name           string
	owner          *exec.Cmd
	input          io.WriteCloser
	cancel         context.CancelFunc
	closed         bool
	// groups is the folder where the Process this session serves lists
	// each command's process group; empty outside a Process.
	groups string
}

// NewSession binds the task duration policy once, before the first command.
// Satisfies: F1.14.
func NewSession(unlimited bool) *Session {
	return &Session{unlimited: unlimited}
}

// Turn returns once every call that reached this session before the caller
// has ended, and keeps the session for the caller until release. A model
// may send several shell calls at once. Taking turns lets each check its
// grants and then run whole, with its own deadline. A call whose context
// ends while it waits gets no turn. Run and RunMounted still refuse a call
// that finds the session in use.
func (s *Session) Turn(ctx context.Context) (release func(), err error) {
	if err := s.line.wait(ctx); err != nil {
		return nil, err
	}
	return sync.OnceFunc(s.line.next), nil
}

// turns gives the calls that share a session one turn at a time, in the
// order they arrive. A call whose context ends while it waits leaves the
// line at once. The zero value has no turn taken.
// Satisfies: F1.19.
type turns struct {
	mu      sync.Mutex
	taken   bool
	waiting []chan struct{}
}

// wait returns once the caller has the turn, or with ctx's error and no
// turn once ctx ends first.
func (t *turns) wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	if !t.taken {
		t.taken = true
		t.mu.Unlock()
		return nil
	}
	turn := make(chan struct{})
	t.waiting = append(t.waiting, turn)
	t.mu.Unlock()
	select {
	case <-turn:
		if ctx.Err() == nil {
			return nil
		}
	case <-ctx.Done():
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if i := slices.Index(t.waiting, turn); i >= 0 {
		t.waiting = slices.Delete(t.waiting, i, i+1)
	} else {
		// The turn came as ctx ended. Hand it on.
		t.pass()
	}
	return ctx.Err()
}

// next ends the turn and gives the next one to the first call in line.
func (t *turns) next() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pass()
}

func (t *turns) pass() {
	if len(t.waiting) == 0 {
		t.taken = false
		return
	}
	close(t.waiting[0])
	t.waiting = t.waiting[1:]
}

// commandContext bounds one command by the time the model asked for, or
// else by def, unless the task has no duration limit. A command the agent
// cannot interrupt would otherwise block the run until the task ends, so a
// hung one still ends. The task's own end ends any command.
// Satisfies: F1.14, F1.19.
func (s *Session) commandContext(ctx context.Context, def time.Duration) (context.Context, context.CancelFunc) {
	if s.call.Wait <= 0 && s.unlimited {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, s.deadline(def))
}

// deadline is the time one command has: the time the model asked for, or
// else def.
func (s *Session) deadline(def time.Duration) time.Duration {
	if s.call.Wait > 0 {
		return s.call.Wait
	}
	return def
}

func (s *Session) docker(ctx context.Context, args ...string) *exec.Cmd {
	dir := s.clientDir
	if dir == "" {
		dir = "/dev/null"
	}
	argv := []string{"--host", "unix://" + s.config.Socket, "--config", dir}
	cmd := exec.CommandContext(ctx, s.config.Executable, append(argv, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/nonexistent", "PATH=/usr/bin:/bin"}
	// The Docker client exits at once on its context; a second more
	// covers a busy machine before its pipes are closed.
	cmd.WaitDelay = time.Second
	return cmd
}

func (s *Session) start(ctx context.Context, config Config) error {
	s.config = config
	if config.Persist {
		if err := s.acquire(); err != nil {
			return err
		}
	}
	s.name = "manager-" + strings.ToLower(rand.Text())
	// An image's VOLUME instructions would add Docker-managed mounts.
	check := s.docker(ctx, "image", "inspect", "--format", `{{.Id}} {{if index .Config "Volumes"}}volumes{{else}}ok{{end}} {{.Os}}`, config.Image)
	out, err := check.Output()
	if err != nil || strings.TrimSpace(string(out)) != config.Image+" ok linux" {
		return unavailable
	}
	life, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	access, err := s.dockerAccess()
	if err != nil {
		return err
	}
	args := append([]string{"run", "--rm", "--pull=never", "--init", "-i", "--name", s.name}, access...)
	cmd := s.docker(life, append(args,
		"--label", "manager.scratch=true",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only",
		"--log-driver=none", "--no-healthcheck", "--env", "HOME=/work", "--workdir", "/work",
		"--entrypoint", "/bin/sh", config.Image, "-c", "echo ready; read -r done || exit 0")...)
	s.input, err = cmd.StdinPipe()
	if err != nil {
		return unavailable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return unavailable
	}
	s.owner = cmd
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	var ready [6]byte
	if _, err := io.ReadFull(stdout, ready[:]); err != nil || string(ready[:]) != "ready\n" {
		return unavailable
	}
	if config.Persist && s.restore(ctx) != nil {
		return restoreFailed
	}
	return nil
}

// Close releases the container's stdin and waits for Docker's auto-removal.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.close()
}

func (s *Session) close() {
	if s.closed {
		return
	}
	s.closed = true
	if s.lock != nil {
		defer s.lock.Close()
	}
	if s.checkout != nil {
		defer s.checkout.Close()
	}
	if s.secondary != nil {
		defer s.secondary.Close()
	}
	if s.input != nil {
		s.input.Close()
	}
	if s.cancel != nil {
		defer s.cancel()
	}
	if s.owner != nil {
		// The container ends when its input closes; 5 seconds lets a busy
		// Docker stop it in order before Manager kills the client.
		timer := time.AfterFunc(5*time.Second, s.cancel)
		defer timer.Stop()
		_ = s.owner.Wait()
	}
}

// limit is the most of a command's output an answer shows unless the
// application sets another.
const limit = services.ShellOutput

// containerDeadline is a container command's default time, startup
// included, unless the model asks for another or the task has no limit.
const containerDeadline = 20 * time.Second

// Run runs one command with the default time and output shown.
func (s *Session) Run(ctx context.Context, config Config, script string) (string, error) {
	return s.Call(ctx, config, script, Call{})
}

// Call accepts only a script. It travels via stdin to sh inside the
// container. Docker diagnostics stay private. A failed or evicted workspace
// cannot silently reopen with different tools or an empty working tree. A
// script holds at most services.RequestLimit, which only bounds the memory
// one call takes.
func (s *Session) Call(ctx context.Context, config Config, script string, call Call) (string, error) {
	if len(script) > services.RequestLimit || strings.TrimSpace(script) == "" || strings.ContainsRune(script, 0) || !utf8.ValidString(script) {
		return "", fmt.Errorf("expected a shell command of 1 to %d bytes", services.RequestLimit)
	}
	if call.Wait < 0 || call.Shown < 0 {
		return "", errors.New("expected a positive timeout_seconds")
	}
	if !s.mu.TryLock() {
		return "", errors.New("isolated shell busy")
	}
	defer s.mu.Unlock()
	s.call = call
	defer func() { s.call = Call{} }()
	if s.closed || ctx.Err() != nil || !config.Host && !config.Valid() || (s.owner != nil || s.lock != nil) && !config.Equal(s.config) {
		return "", unavailable
	}
	if config.Host {
		return s.host(ctx, config, script)
	}
	if !config.Checkout.Equal(Checkout{}) {
		return s.develop(ctx, config, script)
	}
	ctx, cancel := s.commandContext(ctx, containerDeadline)
	defer cancel()
	if s.owner == nil {
		if err := s.start(ctx, config); err != nil {
			s.close()
			return "", err
		}
	}
	// A Docker client failure can return the same exit status as a script.
	// Accept a status only after the in-container shell has started.
	cmd := s.docker(ctx, "exec", "-i", "--workdir", config.directory(), s.name, "/bin/sh", "-c", "printf .; exec /bin/sh -s 2>&1")
	cmd.Stdin = strings.NewReader(script)
	out := &output{cancel: cancel, marker: true, shown: s.call.Shown}
	cmd.Stdout = out
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || out.marker || err != nil && !errors.As(err, &exit) {
		s.close()
		// Docker cannot stop one command in a running container, so the
		// container ends with it. The model learns why and how to go on.
		switch {
		case out.cut:
			return "", fmt.Errorf("isolated shell stopped: the command's output passed %d bytes, so the container and its unsaved files ended. Send long output to a file and read parts of it", out.room())
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return "", fmt.Errorf("isolated shell stopped: the command passed its %d-second deadline, so the container and its unsaved files ended. Set timeout_seconds for more time, up to the time your task has left", int(s.deadline(containerDeadline)/time.Second))
		}
		return "", errors.New("isolated shell stopped or command limit exceeded")
	}
	if config.Persist && err == nil && s.save(ctx) != nil {
		s.close()
		return "", saveFailed
	}
	return fmt.Sprintf("exit=%d\n%s", cmd.ProcessState.ExitCode(), strings.ToValidUTF8(out.buf.String(), "?")), nil
}

type output struct {
	buf    bytes.Buffer
	cancel context.CancelFunc
	marker bool
	// shown is the most of the output the answer shows. Zero is limit.
	shown int
	// cut marks output past the limit. A container command is stopped
	// there with the part that fit. A development command (keep) runs on:
	// buf keeps its first limit bytes, tail at least its last limit bytes,
	// and the rest is only counted. capped marks a file that stopped
	// taking output at outputCap; filed counts its lines.
	cut    bool
	keep   bool
	capped bool
	filed  int
	tail   []byte
	size   int
	breaks int
	last   byte
	// path names the file that receives all of a development command's
	// output once it passes the limit. saved reports that the file holds
	// it all; lost that it could not; full that its folder had no room.
	path  string
	file  *os.File
	saved bool
	lost  bool
	full  bool
}

// room is the most of the output the answer shows.
func (w *output) room() int {
	if w.shown > 0 {
		return w.shown
	}
	return limit
}

// outputFolder bounds the files of full output one copy keeps until its
// next task, as recordLimit bounds its record, so a run of unlimited
// duration cannot fill the host's disk with them. A new file starts only
// while the folder has room for a whole one; otherwise the output is not
// saved, the answer says why, and the command runs on.
const outputFolder = 1 << 30

// outputCap bounds the file that keeps one development command's output
// until the next task, so a runaway command cannot fill the host's disk.
// The command runs on past it, and the answer says how much the file left
// out. Its deadline still ends a command that never stops writing.
const outputCap = 8 << 20

// The model sees this last when Manager stopped a development command at
// its deadline, after its output.
const deadlineCut = "[Manager stopped this command at its %d-second deadline. timeout_seconds sets a command's time, within what your task has left.]"

// result answers for a finished development command. Its own deadline
// stops it with an answer: exit=stopped, its output and a closing note.
// Otherwise it answers with its exit status. Output past the limit is
// shortened to fit it. A parent's stop, a shell that never started or a
// command that could not run is not ok.
func (w *output) result(err error, ctx, parent context.Context, code int, deadline time.Duration) (string, bool) {
	w.close()
	status, stop := fmt.Sprintf("exit=%d\n", code), ""
	var exit *exec.ExitError
	switch {
	case w.marker || parent.Err() != nil:
		return "", false
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		stop = fmt.Sprintf(deadlineCut, int(deadline/time.Second))
	case ctx.Err() != nil || err != nil && !errors.As(err, &exit):
		return "", false
	}
	if stop != "" {
		status = "exit=stopped\n"
	}
	switch {
	case w.cut:
		return w.shorten(status, stop), true
	case stop == "":
		return status + strings.ToValidUTF8(w.buf.String(), "?"), true
	}
	text := w.buf.Bytes()[:min(w.buf.Len(), w.room()-len(status)-len(stop)-1)]
	return status + strings.ToValidUTF8(string(text), "?") + "\n" + stop, true
}

// shorten fits output past the room into it: the head up to a line
// break, one marker naming what is left out in line numbers sed counts,
// the tail from a line start, the real sizes and the file that holds it
// all. A cut falls back to a whole character where a line would take more
// than half its part.
func (w *output) shorten(status, stop string) string {
	lines := w.breaks
	if w.last != '\n' {
		lines++
	}
	// The example reads about half the room from the first line left out.
	notes := func(first, end int) string {
		note := fmt.Sprintf("[Full output not saved: %d bytes, %s; only what is shown remains.]", w.size, plural(lines, "line"))
		if w.full {
			note = fmt.Sprintf("[Full output not saved: %d bytes, %s. This run's files of full output already hold the 1 GiB a copy keeps until your next task.]", w.size, plural(lines, "line"))
		}
		if w.saved && w.capped {
			note = fmt.Sprintf("[Full output: %d bytes, %s. Its first %d bytes, %s, are in %s, kept until your next task; the other %d bytes were not saved. sed -n '%d,%dp' %s shows lines left out.]", w.size, plural(lines, "line"), outputCap, plural(w.filed, "line"), w.path, w.size-outputCap, min(first, w.filed), min(end, w.filed), quote(w.path))
		} else if w.saved {
			note = fmt.Sprintf("[Full output: %s, %d bytes, %s, kept until your next task. sed -n '%d,%dp' %s shows lines left out.]", w.path, w.size, plural(lines, "line"), first, end, quote(w.path))
		}
		if stop != "" {
			note += "\n" + stop
		}
		return note
	}
	room := w.room() - len(status) - len(fmt.Sprintf(omitted, lines, lines, w.size)) - len(notes(lines, lines)) - 3
	all := w.buf.Bytes()
	head := all[:room/2]
	if i := bytes.LastIndexByte(head, '\n'); i >= len(head)/2 {
		head = head[:i+1]
	} else {
		for n := 1; n < utf8.UTFMax && len(head) > 0 && !utf8.RuneStart(all[len(head)]); n++ {
			head = head[:len(head)-1]
		}
	}
	tail := w.tail[len(w.tail)-(room-len(head)):]
	if w.tail[len(w.tail)-len(tail)-1] != '\n' {
		if i := bytes.IndexByte(tail, '\n'); i >= 0 && i < len(tail)/2 {
			tail = tail[i+1:]
		} else {
			for n := 1; n < utf8.UTFMax && len(tail) > 0 && !utf8.RuneStart(tail[0]); n++ {
				tail = tail[1:]
			}
		}
	}
	// Line numbers of the first and the last byte left out.
	first := bytes.Count(head, []byte{'\n'}) + 1
	last := w.breaks - bytes.Count(tail, []byte{'\n'}) + 1
	if w.tail[len(w.tail)-len(tail)-1] == '\n' {
		last--
	}
	var b strings.Builder
	b.WriteString(status)
	b.WriteString(strings.ToValidUTF8(string(head), "?"))
	if len(head) > 0 && head[len(head)-1] != '\n' {
		b.WriteByte('\n')
	}
	b.WriteString(omission(first, last, w.size-len(head)-len(tail)) + "\n")
	b.WriteString(strings.ToValidUTF8(string(tail), "?"))
	if len(tail) > 0 && tail[len(tail)-1] != '\n' {
		b.WriteByte('\n')
	}
	left := w.size - len(head) - len(tail)
	b.WriteString(notes(first, first+max(0, min(last-first, (w.room()/2)*(last-first+1)/left-1))))
	return b.String()
}

const omitted = "[lines %d-%d, %d bytes omitted]"

func omission(first, last, size int) string {
	if first == last {
		return fmt.Sprintf("[line %d, %d bytes omitted]", first, size)
	}
	return fmt.Sprintf(omitted, first, last, size)
}

// quote makes a path one shell word, whatever characters it holds.
func quote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

func (w *output) Write(p []byte) (int, error) {
	n := len(p)
	if w.marker && n > 0 {
		if p[0] != '.' {
			w.cancel()
			return 0, unavailable
		}
		w.marker = false
		p = p[1:]
	}
	if w.keep {
		if err := w.count(p); err != nil {
			return 0, err
		}
		return n, nil
	}
	if len(p) > w.room()-w.buf.Len() {
		w.buf.Write(p[:w.room()-w.buf.Len()])
		w.cut = true
		w.cancel()
		return 0, unavailable
	}
	_, err := w.buf.Write(p)
	return n, err
}

// count takes the output of a development command, which runs on past
// the room and past outputCap. It holds a bounded head and tail, never the
// whole output, and its file takes the first outputCap bytes.
func (w *output) count(p []byte) error {
	if w.size+len(p) > w.room() && w.file == nil && !w.lost && w.path != "" {
		w.open()
	}
	if w.file != nil && !w.capped {
		kept := p[:min(len(p), outputCap-w.size)]
		if _, err := w.file.Write(kept); err != nil {
			w.drop()
		} else if len(kept) < len(p) {
			w.capped = true
			w.filed = w.breaks + bytes.Count(kept, []byte{'\n'})
			if end := append([]byte{w.last}, kept...); end[len(end)-1] != '\n' {
				w.filed++
			}
		}
	}
	w.buf.Write(p[:min(len(p), w.room()-w.buf.Len())])
	w.size += len(p)
	w.cut = w.size > w.room()
	w.breaks += bytes.Count(p, []byte{'\n'})
	if len(p) > 0 {
		w.last = p[len(p)-1]
	}
	w.tail = append(w.tail, p[max(0, len(p)-w.room()):]...)
	if len(w.tail) > 2*w.room() {
		w.tail = append(w.tail[:0], w.tail[len(w.tail)-w.room():]...)
	}
	return nil
}

// open starts the file with the output so far, in a folder of mode 0700,
// as a new file of mode 0600 and never through a link. Any failure leaves
// the output unsaved and the command running.
func (w *output) open() {
	dir := filepath.Dir(w.path)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) || project.CheckHome(dir) != nil {
		w.lost = true
		return
	}
	if folderSize(dir) > outputFolder-outputCap {
		w.lost, w.full = true, true
		return
	}
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		w.lost = true
		return
	}
	w.file = f
	if _, err := f.Write(w.buf.Bytes()); err != nil {
		w.drop()
	}
}

// folderSize adds up the regular files in dir.
func folderSize(dir string) int64 {
	files, err := os.ReadDir(dir)
	var total int64
	for _, file := range files {
		if info, e := file.Info(); e == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	if err != nil {
		return outputFolder
	}
	return total
}

// drop removes a file that cannot hold all the output.
func (w *output) drop() {
	w.file.Close()
	os.Remove(w.path)
	w.file, w.lost = nil, true
}

// close ends the file once the command can write no more.
func (w *output) close() {
	if w.file == nil {
		return
	}
	if w.saved = w.file.Close() == nil; !w.saved {
		os.Remove(w.path)
	}
	w.file = nil
}
