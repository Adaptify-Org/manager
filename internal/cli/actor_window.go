package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"manager/internal/project"
)

// tmux supplies a durable controlling terminal and window switcher, not
// identities, authorization or saved history. Use one private server per
// team. Never use a workspace executable, user config or the default server.
func actorMux(ctx context.Context, team *partnerTeam, args ...string) (*exec.Cmd, error) {
	if project.CheckHome(team.Dir) != nil || !filepath.IsAbs(team.Dir) {
		return nil, errTeamUnavailable
	}
	return privateMux(ctx, team.Dir, "actors.sock", args...)
}

// Only the socket and the session namespaces differ between personal
// windows and registered Actors. Neither uses the user's default server.
func privateMux(ctx context.Context, dir, socket string, args ...string) (*exec.Cmd, error) {
	if !filepath.IsAbs(dir) || project.CheckHome(dir) != nil {
		return nil, errors.New("private Manager directory required")
	}
	var bin string
	for _, path := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux"} {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			bin = path
			break
		}
	}
	if bin == "" {
		return nil, errors.New("persistent Manager windows require tmux in a standard installation directory")
	}
	sock := filepath.Join(dir, socket)
	if st, err := os.Lstat(sock); err == nil && st.Mode()&os.ModeSocket == 0 || err != nil && !os.IsNotExist(err) {
		return nil, errors.New("unsafe Manager terminal socket")
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-f", "/dev/null", "-S", sock}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "LANG", "LC_CTYPE", "LC_ALL", "TERM", "COLORTERM", "TZ"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd, nil
}

// A fresh, short-lived rendezvous carries only this launch's settings. In
// particular, no model credentials go in tmux argv, server environment,
// shell history, registry or a file. The child cannot accept a second launch.
func startActorWindow(team *partnerTeam, q actorLaunch) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	q.Dir, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if project.CheckHome(team.Dir) != nil || !filepath.IsAbs(team.Dir) {
		return errTeamUnavailable
	}
	endpoint := filepath.Join(team.Dir, "w-"+rand.Text()[:16])
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		return fmt.Errorf("cannot create private launch socket (check Manager home length): %w", err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	has, err := actorMux(ctx, team, "has-session", "-t", "=actors")
	if err != nil {
		return err
	}
	args := []string{"new-session", "-d", "-s", "actors", "-x", "120", "-y", "38"}
	if has.Run() == nil {
		args = []string{"new-window", "-d", "-t", "=actors:"}
	}
	// Multiple argv elements tell tmux to exec directly, without a shell.
	args = append(args, "-n", q.Name, "--", exe, "__actor_window", endpoint)
	cmd, err := actorMux(ctx, team, args...)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("could not open Actor terminal: %w (%q)", err, out)
	}
	ln.SetDeadline(time.Now().Add(8 * time.Second))
	conn, err := ln.AcceptUnix()
	if err != nil {
		return errors.New("Actor window did not connect")
	}
	defer conn.Close()
	ln.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	q.Env = map[string]string{}
	for _, key := range actorEnvironment(q.Args) {
		if v, ok := os.LookupEnv(key); ok {
			q.Env[key] = v
		}
	}
	var reply string
	if json.NewEncoder(conn).Encode(q) != nil || json.NewDecoder(io.LimitReader(conn, 16384)).Decode(&reply) != nil {
		return errors.New("Actor startup not confirmed · check manager ps")
	}
	if reply != "ready" {
		return fmt.Errorf("Actor not opened: %s", reply)
	}
	return nil
}

func actorEnvironment(args []string) []string {
	names := []string{"HOME", "USER", "LOGNAME", "PATH", "SHELL", "TMPDIR", "TZ", "LANG", "LC_CTYPE", "LC_ALL", "XDG_CONFIG_HOME", "ZDOTDIR", "SSH_AUTH_SOCK", "DOCKER_HOST", "DOCKER_CONTEXT", "MANAGER_HOME", "AGENT_RUNTIME_HOME"}
	if slices.Contains(args, "--provider") {
		names = append(names, "MANAGER_BASE_URL", "MANAGER_API_KEY", "MANAGER_MODEL")
	}
	if slices.Contains(args, "--claude") {
		names = append(names, "CLAUDE_CONFIG_DIR")
	}
	return names
}

func runActorWindow(endpoint string) error {
	if !actorTTY() || !filepath.IsAbs(endpoint) || project.CheckHome(filepath.Dir(endpoint)) != nil {
		return errTeamUnavailable
	}
	conn, err := net.DialTimeout("unix", endpoint, 5*time.Second)
	if err != nil {
		return errTeamUnavailable
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	var q actorLaunch
	if json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&q) != nil || !filepath.IsAbs(q.Dir) {
		return errTeamUnavailable
	}
	run := func() error {
		// A second Actor can have a different PATH or account from the first.
		for _, key := range actorEnvironment(q.Args) {
			if v, ok := q.Env[key]; ok {
				if os.Setenv(key, v) != nil {
					return errTeamUnavailable
				}
			} else {
				os.Unsetenv(key)
			}
		}
		if err := os.Chdir(q.Dir); err != nil {
			return err
		}
		os.Setenv("PWD", q.Dir)
		return q.run(func() error {
			if err := json.NewEncoder(conn).Encode("ready"); err != nil {
				return err
			}
			return conn.Close()
		})
	}
	err = run()
	if err != nil {
		_ = json.NewEncoder(conn).Encode(err.Error())
	}
	return err
}

func attachActors(team *partnerTeam, name string) error {
	if !actorTTY() {
		return errors.New("Actor attach needs a terminal")
	}
	r, err := team.snapshot()
	if err != nil {
		return err
	}
	target := "=actors"
	if name != "" {
		p := r.Live(name)
		if p == nil || p.Definition.Agent.Driver != "harness" {
			return errors.New("Actor is not online")
		}
		target += ":=" + name
	}
	cmd, err := actorMux(context.Background(), team, "attach-session", "-E", "-t", target)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
