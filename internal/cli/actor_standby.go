package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"manager/internal/capacity"
	"manager/internal/direct"
	"manager/internal/project"
	"manager/runtime"
)

func parseIntent(target string) (string, int, error) {
	id, rev, ok := strings.Cut(target, "@")
	n, err := strconv.Atoi(rev)
	if !ok || len(id) != 12 || err != nil || n < 1 || strconv.Itoa(n) != rev || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", 0, errors.New("expected GOAL_ID@REVISION · see board goals")
	}
	return id, n, nil
}

// Only the launching operator can supply these settings. This structure is
// transferred once via an inherited pipe, never saved to the registry.
type standbyLaunch struct {
	Team, Actor, Project, Workspace, From, Goal string
	Revision                                    uint64
	Intent                                      int
	Until                                       time.Time
	Provider, Model, Base, Key                  string
}

func actorStandby(args []string) error {
	if len(args) < 2 {
		return errors.New(actorUsage)
	}
	f := flag.NewFlagSet("actor standby", flag.ContinueOnError)
	var q standbyLaunch
	f.StringVar(&q.Project, "project", "work", "Board project")
	f.StringVar(&q.Workspace, "workspace", "shared", "Board workspace")
	f.StringVar(&q.From, "from", "", "one trusted peer or @user")
	f.StringVar(&q.Provider, "provider", "", "API protocol")
	f.StringVar(&q.Model, "model", "", "explicit model")
	goal := f.String("goal", "", "ID@REVISION")
	duration := f.Duration("for", 0, "one turn within 1h")
	only := f.Bool("board-only", false, "no shell, files or private chat")
	if f.Parse(args[2:]) != nil || f.NArg() != 0 || !*only || *duration <= 0 || *duration > time.Hour || q.From == "" || q.Model == "" || q.Provider == "" {
		return errors.New(actorUsage)
	}
	var err error
	q.Goal, q.Intent, err = parseIntent(*goal)
	if err != nil {
		return err
	}
	team, err := selectPartnerTeam(args[0])
	if err != nil {
		return err
	}
	q.Team, q.Actor, q.Revision = team.ID, args[1], team.revision
	q.Until = time.Now().UTC().Add(*duration)
	q.Base, q.Key = os.Getenv("MANAGER_BASE_URL"), os.Getenv("MANAGER_API_KEY")
	if err = q.start(); err != nil {
		return err
	}
	fmt.Printf("%s offline · standby for new %s request on %s · one paid Board-only turn until %s (may use multiple calls) · manager actor pause %s %s\n", q.Actor, q.From, *goal, q.Until.Local().Format(time.RFC3339), q.Team, q.Actor)
	return nil
}

func (q standbyLaunch) start() error {
	home, err := managerHome()
	if err != nil || project.CheckHome(home) != nil {
		return errTeamUnavailable
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer read.Close()
	defer write.Close()
	_ = read.SetReadDeadline(time.Now().Add(10 * time.Second))
	cmd := exec.Command(exe, "__actor_standby")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "MANAGER_HOME=" + home, "HOME=" + os.Getenv("HOME")}
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{write}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	write.Close()
	started := false
	defer func() {
		if !started {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if err = json.NewEncoder(input).Encode(q); err != nil {
		return errors.New("could not transfer standby settings")
	}
	input.Close()
	var reply string
	if err = json.NewDecoder(io.LimitReader(read, 4096)).Decode(&reply); err != nil {
		return errors.New("standby not confirmed · check manager ps")
	}
	if reply != "ready" {
		return errors.New(reply)
	}
	started = true
	return cmd.Process.Release()
}

func runStandby() error {
	out := os.NewFile(3, "standby-ready")
	if out == nil {
		return errTeamUnavailable
	}
	defer out.Close()
	for _, f := range []*os.File{out, os.Stdin} {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
			return errTeamUnavailable
		}
	}
	var q standbyLaunch
	if json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&q) != nil {
		return errTeamUnavailable
	}
	os.Stdin.Close()
	err := q.wait(func() error {
		if err := json.NewEncoder(out).Encode("ready"); err != nil {
			return err
		}
		return out.Close()
	})
	if err != nil {
		_ = json.NewEncoder(out).Encode(err.Error())
	}
	return err
}

func (q standbyLaunch) wait(ready func() error) error {
	team, err := selectPartnerTeam(q.Team)
	if err != nil || team.ID != q.Team || team.revision != q.Revision {
		return errTeamUnavailable
	}
	home, err := managerHome()
	if err != nil || project.CheckHome(home) != nil {
		return errTeamUnavailable
	}
	addr, err := boardAddress(team.Project, q.Project, q.Workspace)
	if err != nil {
		return err
	}
	r, err := team.snapshot()
	if err != nil {
		return err
	}
	h, err := open(team.Project)
	if err != nil {
		return err
	}
	// This constructs an empty in-memory binding; no provider I/O or login.
	chat, err := direct.ColdBoard(q.Team+":"+q.Actor, q.Provider, q.Base, q.Key, q.Model)
	if err != nil {
		return err
	}
	waiter, err := h.Standby(q.Actor, q.Revision, addr, q.Goal, q.Intent, q.From, q.Until)
	if err != nil {
		return err
	}
	defer waiter.Close()
	parent, stop := interrupt()
	defer stop()
	ctx, cancel := context.WithDeadline(parent, q.Until)
	defer cancel()
	if err = ready(); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		ok, err := waiter.Pending()
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		// The global slot is held through the last provider call and cleanup.
		release, _ := capacity.Acquire(home, 1)
		if release == nil {
			continue
		}
		if current, err := team.snapshot(); err != nil || current.Revision != q.Revision {
			release()
			return errTeamUnavailable
		}
		lease, turn, err := waiter.Activate(ctx, chat.ID)
		if err != nil {
			release()
			if errors.Is(err, runtime.ErrStandbyDeferred) {
				continue
			}
			return err
		}
		defer release()
		defer lease.Close()
		role := r.Actors[q.Actor].Role
		return runColdTurn(ctx, lease, turn, chat, q.Actor, role, r.Roles[role].Brief)
	}
}

func runColdTurn(ctx context.Context, lease *runtime.Harness, turn *runtime.BoardTurn, chat *direct.Chat, name, role, brief string) error {
	_, err := lease.RunBoardTurn(ctx, turn, func(ctx context.Context) (string, error) {
		if !chat.BoardOnly() || turn.Shell || turn.Kind != "need" {
			return "", errTeamUnavailable
		}
		binding := &direct.ActorMessaging{Actor: name, Role: role, Brief: brief, Scope: ".", Tools: []string{"board"}, Call: lease.Call,
			Valid: func(s string) bool { return runtime.UniqueFields([]byte(s)) }, Working: func(bool) error { return errTeamUnavailable }}
		if err := chat.SetMessaging(binding); err != nil {
			return "", err
		}
		return chat.SubmitBoard(ctx, turn.Label(), false, false, func(direct.Update) {})
	})
	return err
}
