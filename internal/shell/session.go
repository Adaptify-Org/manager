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
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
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
}

var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var unavailable = errors.New("isolated shell unavailable")

// Valid requires a local Unix socket and an immutable image ID.
func (c Config) Valid() bool {
	if c.Terminal != (Terminal{}) && (!c.Terminal.Valid() || c.Checkout != (Checkout{}) || c.review) {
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

// Session owns one container for one provider's stdio MCP session. The
// container's main process exits on stdin EOF, including a lost MCP process.
// Commands use separate shells but share the same in-memory working tree.
type Session struct {
	unlimited bool
	clientDir string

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
}

// NewSession binds the task duration policy once, before the first command.
// Satisfies: F1.14.
func NewSession(unlimited bool) *Session {
	return &Session{unlimited: unlimited}
}

func (s *Session) commandContext(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if s.unlimited {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, limit)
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
		"--pids-limit=64", "--cpus=1",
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
		timer := time.AfterFunc(5*time.Second, s.cancel)
		defer timer.Stop()
		_ = s.owner.Wait()
	}
}

const limit = 16 << 10

// Run accepts only a script. It travels via stdin to sh inside the
// container. Docker diagnostics stay private. A failed or evicted workspace
// cannot silently reopen with different tools or an empty working tree.
func (s *Session) Run(ctx context.Context, config Config, script string) (string, error) {
	if len(script) > limit || strings.TrimSpace(script) == "" || strings.ContainsRune(script, 0) || !utf8.ValidString(script) {
		return "", errors.New("expected a shell command of 1 to 16384 bytes")
	}
	if !s.mu.TryLock() {
		return "", errors.New("isolated shell busy")
	}
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil || !config.Valid() || (s.owner != nil || s.lock != nil) && config != s.config {
		return "", unavailable
	}
	if config.Checkout != (Checkout{}) {
		return s.develop(ctx, config, script)
	}
	ctx, cancel := s.commandContext(ctx, 20*time.Second)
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
	out := &output{cancel: cancel, marker: true}
	cmd.Stdout = out
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || out.marker || err != nil && !errors.As(err, &exit) {
		s.close()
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
	// cut marks output past the limit: the part that fit is kept and the
	// command is stopped.
	cut bool
}

// The model sees one of these last when Manager's own limit stopped a
// development command, after the output that fit.
const (
	outputCut   = "[Manager stopped this command because its output passed 16 KiB. Send long output to a file and read parts of it.]"
	deadlineCut = "[Manager stopped this command at its %d-second deadline. Split long work into shorter commands.]"
)

// result answers for a finished command. Output past the limit, or the
// command's own deadline while its parent's context held, stops it with an
// answer: exit=stopped, the output that fits 16 KiB with the note, and the
// note. A parent's stop, a shell that never started or a command that
// could not run is not ok.
func (w *output) result(err error, ctx, parent context.Context, code int, deadline time.Duration) (string, bool) {
	note := fmt.Sprintf(deadlineCut, int(deadline/time.Second))
	var exit *exec.ExitError
	switch {
	case w.marker || parent.Err() != nil:
		return "", false
	case w.cut:
		note = outputCut
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
	case ctx.Err() != nil || err != nil && !errors.As(err, &exit):
		return "", false
	default:
		return fmt.Sprintf("exit=%d\n%s", code, strings.ToValidUTF8(w.buf.String(), "?")), true
	}
	const status = "exit=stopped\n"
	text := w.buf.Bytes()[:min(w.buf.Len(), limit-len(status)-len(note)-1)]
	return status + strings.ToValidUTF8(string(text), "?") + "\n" + note, true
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
	if len(p) > limit-w.buf.Len() {
		w.buf.Write(p[:limit-w.buf.Len()])
		w.cut = true
		w.cancel()
		return 0, unavailable
	}
	_, err := w.buf.Write(p)
	return n, err
}
