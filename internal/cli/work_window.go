package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"
	"manager/internal/direct"
	"manager/internal/project"
)

// The terminal is a client. The private server owns the actual TTY, so
// closing a tab doesn't signal the chat, its tools, or its child task.
const workSocket = "windows.sock"

func workWindowKind(args []string) string {
	if len(args) == 0 || len(args) == 1 && args[0] == "tasks" {
		return "tasks"
	}
	partner, ok := partnerArgs(args)
	if args[0] == "harness" {
		partner, ok = args[1:], true
	}
	if !ok {
		if args[0] == "center" || len(args) >= 3 && args[0] == "-p" && args[2] == "center" {
			return "center"
		}
		return ""
	}
	// Local library operations, scripts and explicitly nonpersistent or
	// line-based sessions must still use the caller's own stdio and exit code.
	if len(partner) > 0 && !strings.HasPrefix(partner[0], "-") {
		return ""
	}
	for _, arg := range partner {
		flag, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if strings.HasPrefix(arg, "-") {
			switch flag {
			case "h", "help", "p", "print", "plain", "ephemeral", "setup":
				return ""
			}
		}
	}
	return "chat"
}

// A reconnect is explicit, never a guess about which saved conversation
// to resume. Scope it by canonical launch folder, not the current task cwd.
func windowScope() (home, dir, prefix string, err error) {
	home, err = autoUpdateHome()
	if err != nil {
		return
	}
	dir, err = os.Getwd()
	if err != nil {
		return
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	prefix = fmt.Sprintf("w-%x-", sha256.Sum256([]byte(dir)))
	return
}

func workWindows(args []string) error {
	list := args[0] == "windows"
	if list && len(args) != 1 || !list && (len(args) > 2 || !interactiveTerminal()) {
		return errors.New("use manager windows or manager attach [ID] in a terminal")
	}
	home, _, prefix, err := windowScope()
	if err != nil {
		return err
	}
	var rows []string
	if _, err := os.Lstat(filepath.Join(home, workSocket)); !os.IsNotExist(err) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		cmd, err := privateMux(ctx, home, workSocket, "list-sessions", "-F", "#{session_name} #{session_attached}")
		if err != nil {
			return err
		}
		out, err := cmd.Output()
		if err == nil {
			rows = strings.Split(string(out), "\n")
		}
	}
	var names []string
	for _, row := range rows {
		name, clients, ok := strings.Cut(row, " ")
		if !ok || !strings.HasPrefix(name, prefix) {
			continue
		}
		kind, id, ok := strings.Cut(strings.TrimPrefix(name, prefix), "-")
		if !ok || (kind != "chat" && kind != "tasks" && kind != "center") || len(id) != 12 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			continue
		}
		state := "attached"
		if clients == "0" {
			state = "detached"
		}
		if list {
			fmt.Printf("%s  %-6s  %s\n", id, kind, state)
		}
		if list || clients == "0" && (len(args) == 1 || args[1] == id) {
			names = append(names, name)
		}
	}
	if list {
		if len(names) == 0 {
			fmt.Println("No Manager windows here")
		}
		return nil
	}
	if len(names) != 1 {
		return errors.New("choose one detached window here: manager windows · manager attach ID")
	}
	return attachWorkWindow(home, names[0])
}

func attachWorkWindow(home, name string) error {
	cmd, err := privateMux(context.Background(), home, workSocket, "attach-session", "-E", "-t", "="+name)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

type workLaunch struct {
	Dir   string
	Args  []string
	Env   map[string]string
	Task  string // confirmed fingerprint, never a command or path
	Fresh bool
	Back  string // originating pane, in the same private session only
}

// Never put a provider key, task text or a user's shell arguments into
// tmux options, the tmux environment, a file or a shell command string.
func startWorkWindow(kind string, args []string) error {
	home, dir, prefix, err := windowScope()
	if err != nil {
		return err
	}
	// /update execs the new binary on the existing durable terminal.
	if strings.HasPrefix(os.Getenv("TMUX"), filepath.Join(home, workSocket)+",") && os.Getenv("TMUX_PANE") != "" {
		return runCLI(args)
	}
	name := prefix + kind + "-" + rand.Text()[:12]
	if err := launchWindow(home, name, "", workLaunch{Dir: dir, Args: args}); err != nil {
		return err
	}
	return attachWorkWindow(home, name)
}

func (w taskWindow) open(stamp string, fresh bool) error {
	if w.session == "" {
		return errors.New("no Manager window")
	}
	return launchWindow(w.home, w.session, w.pane, workLaunch{Dir: w.dir, Args: []string{"tasks"}, Task: stamp, Fresh: fresh, Back: w.pane})
}

func launchWindow(home, name, pane string, q workLaunch) error {
	var err error
	if err = os.Mkdir(home, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err = project.CheckHome(home); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	endpoint := filepath.Join(home, "w-"+rand.Text()[:16])
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		return fmt.Errorf("cannot create private window socket: %w", err)
	}
	defer ln.Close()
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		w, h = 100, 28
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	args := []string{"new-session", "-d", "-s", name, "-x", fmt.Sprint(w), "-y", fmt.Sprint(h), "--", exe, "__work_window", endpoint, ";", "set-option", "-t", "=" + name + ":", "status", "off", ";", "set-option", "-t", "=" + name + ":", "destroy-unattached", "off"}
	if pane != "" {
		args = []string{"new-window", "-t", "=" + name + ":", "--", exe, "__work_window", endpoint}
	}
	cmd, err := privateMux(ctx, home, workSocket, args...)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("cannot start Manager window: %w (%q)", err, out)
	}
	ln.SetDeadline(time.Now().Add(8 * time.Second))
	conn, err := ln.AcceptUnix()
	if err != nil {
		return err
	}
	ln.Close()
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	q.Env = map[string]string{}
	for _, key := range workEnvironment() {
		if value, ok := os.LookupEnv(key); ok {
			q.Env[key] = value
		}
	}
	if err = json.NewEncoder(conn).Encode(q); err != nil {
		return err
	}
	conn.Close()
	return nil
}

func workEnvironment() []string {
	return append(actorEnvironment([]string{"--provider", "--claude"}), "NO_COLOR", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "CODEX_HOME", "KB_OPENAI_BASE_URL", "KB_API_KEY_OPENAI")
}

func runWorkWindow(endpoint string) error {
	if !interactiveTerminal() || !filepath.IsAbs(endpoint) || project.CheckHome(filepath.Dir(endpoint)) != nil {
		return errors.New("invalid window launch")
	}
	conn, err := net.DialTimeout("unix", endpoint, 5*time.Second)
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	var q workLaunch
	err = json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&q)
	conn.Close()
	if err != nil || !filepath.IsAbs(q.Dir) || workWindowKind(q.Args) == "" {
		return errors.New("invalid window settings")
	}
	for _, key := range workEnvironment() {
		if value, ok := q.Env[key]; ok {
			err = os.Setenv(key, value)
		} else {
			err = os.Unsetenv(key)
		}
		if err != nil {
			return err
		}
	}
	if err = os.Chdir(q.Dir); err != nil {
		return err
	}
	os.Setenv("PWD", q.Dir)
	if q.Back != "" && len(q.Args) == 1 && q.Args[0] == "tasks" {
		store, openErr := direct.OpenTree()
		if openErr != nil {
			return openErr
		}
		err = browseTasks(store, q.Task, q.Fresh, q.Back)
	} else {
		err = runCLI(q.Args)
	}
	if err != nil {
		// Leave startup errors visible even if the child failed before attach.
		fmt.Fprintln(os.Stderr, err, "\r\nEnter to close")
		var b [1]byte
		os.Stdin.Read(b[:])
	}
	return nil
}
