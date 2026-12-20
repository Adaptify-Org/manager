package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"golang.org/x/term"
	"manager/internal/board"
	"manager/internal/direct"
	"manager/runtime"
)

const actorUsage = `manager actor open TEAM ACTOR (--shell | --board-only) (--chatgpt | --claude | --provider PROTOCOL)
  [--model ID] [--effort LEVEL] [--project work] [--workspace shared] [--scope .]
  [-c | --resume ID | --adopt FULL_PRIVATE_ID] [--detach]
manager actor attach TEAM [ACTOR]
manager actor listen TEAM ACTOR --from PEER[,PEER] --turns N --for 1h [--allow-shell]
manager actor pause TEAM ACTOR
manager actor standby TEAM ACTOR --goal ID@REV --from PEER --for 1h --board-only --provider PROTOCOL --model ID
  [--project work] [--workspace shared]

Standby permits one paid, headless reply to a NEW invitation on that work
from one Actor or @user. Up to 1h; multiple model calls possible. Explicit
API route only. No shell, adopted history, or automatic follow-up.

Listen permits paid Board turns on this exact window (including outstanding
invitations), up to 32 turns and 24 hours. --allow-shell also enables native
Bash during those turns. Pause revokes this grant; quitting expires it.

--board-only grants Board and peer discovery without Bash or file tools.
--shell grants native Bash as your OS user, including real files and network.
Only open trusted workspaces. Board contributions are shared; a transcript is not.
Ctrl-b w switches windows, Ctrl-b d detaches. /quit closes one Actor.`

// Only the launching operator selects the provider, host access, and Board.
// A registered role does not authorize unattended activation.
type actorLaunch struct {
	Team, Name, Project, Workspace, Scope, Adopt, Dir string
	Revision                                          uint64
	Args                                              []string
	Env                                               map[string]string
}

func parseActor(args []string) (actorLaunch, bool, error) {
	var q actorLaunch
	if len(args) < 2 {
		return q, false, errors.New(actorUsage)
	}
	q.Team, q.Name = args[0], args[1]
	f := flag.NewFlagSet("actor open", flag.ContinueOnError)
	f.Usage = func() { fmt.Fprintln(f.Output(), actorUsage) }
	shell := f.Bool("shell", false, "")
	boardOnly := f.Bool("board-only", false, "")
	detach := f.Bool("detach", false, "")
	plan := f.Bool("chatgpt", false, "")
	claude := f.Bool("claude", false, "")
	provider := f.String("provider", "", "")
	model := f.String("model", "", "")
	effort := f.String("effort", "", "")
	latest := f.Bool("c", false, "")
	resume := f.String("resume", "", "")
	f.StringVar(&q.Adopt, "adopt", "", "")
	f.StringVar(&q.Project, "project", "work", "")
	f.StringVar(&q.Workspace, "workspace", "shared", "")
	f.StringVar(&q.Scope, "scope", ".", "")
	if err := f.Parse(args[2:]); err != nil {
		return q, false, err
	}
	if *shell == *boardOnly || *boardOnly && q.Adopt != "" || f.NArg() != 0 || !board.ValidScope(q.Scope) || *latest && *resume != "" || q.Adopt != "" && (*latest || *resume != "") {
		return q, false, errors.New(actorUsage)
	}
	q.Args = []string{"--shell"}
	if *boardOnly {
		q.Args = []string{"--chat-only"}
	}
	switch {
	case *plan && !*claude && *provider == "":
		q.Args = append(q.Args, "--chatgpt")
	case *claude && !*plan && *provider == "":
		q.Args = append(q.Args, "--claude")
	case !*plan && !*claude && (*provider == "openai-chat" || *provider == "openai-responses" || *provider == "anthropic"):
		if os.Getenv("MANAGER_BASE_URL") == "" || os.Getenv("MANAGER_API_KEY") == "" || *model == "" && os.Getenv("MANAGER_MODEL") == "" {
			return q, false, errors.New("--provider requires explicit MANAGER_BASE_URL, MANAGER_API_KEY and model")
		}
		q.Args = append(q.Args, "--provider", *provider)
	default:
		return q, false, errors.New(actorUsage)
	}
	if *model != "" {
		q.Args = append(q.Args, "--model", *model)
	}
	if *effort != "" {
		q.Args = append(q.Args, "--effort", *effort)
	}
	if *latest {
		q.Args = append(q.Args, "-c")
	}
	if *resume != "" {
		q.Args = append(q.Args, "--resume", *resume)
	}
	return q, *detach, nil
}

func actorCommand(args []string) error {
	if len(args) < 2 {
		return errors.New(actorUsage)
	}
	if args[0] == "standby" {
		return actorStandby(args[1:])
	}
	if args[0] == "listen" || args[0] == "pause" {
		return actorParticipation(args)
	}
	if args[0] == "attach" {
		if len(args) > 3 {
			return errors.New(actorUsage)
		}
		team, err := selectPartnerTeam(args[1])
		if err != nil {
			return err
		}
		name := ""
		if len(args) == 3 {
			name = args[2]
		}
		return attachActors(team, name)
	}
	q, detach, err := parseActor(args[1:])
	if err != nil {
		return err
	}
	if !detach && !actorTTY() {
		return errors.New("use a terminal or --detach")
	}
	team, err := selectPartnerTeam(q.Team)
	if err != nil {
		return err
	}
	q.Team, q.Revision = team.ID, team.revision
	if _, _, err = q.resolve(team); err != nil {
		return err
	}
	if err := startActorWindow(team, q); err != nil {
		return err
	}
	if detach {
		fmt.Printf("%s online · manager actor attach %s %s\n", q.Name, team.ID, q.Name)
		return nil
	}
	return attachActors(team, q.Name)
}

func actorTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

func (q actorLaunch) resolve(team *partnerTeam) (runtime.Registry, runtime.InboxAddress, error) {
	r, err := team.snapshot()
	addr, problem := boardAddress(team.Project, q.Project, q.Workspace)
	if err != nil || team.ID != q.Team || r.Revision != q.Revision {
		return r, addr, errTeamUnavailable
	}
	if problem != nil {
		return r, addr, problem
	}
	if r.Actors[q.Name].Agent.Driver != "harness" {
		return r, addr, errors.New("select a registered harness Actor")
	}
	if r.Live(q.Name) != nil {
		return r, addr, errors.New("Actor already online · use manager actor attach TEAM ACTOR")
	}
	if !board.ValidScope(q.Scope) || len(r.AccessFor(q.Name).Networks) == 0 {
		return r, addr, errors.New("Actor needs a Board network, mcp.call and a valid scope")
	}
	return r, addr, nil
}

func (q actorLaunch) owner(r runtime.Registry, addr runtime.InboxAddress) string {
	a := r.Actors[q.Name]
	data, _ := json.Marshal([]any{"actor-session-v1", q.Team, q.Name, a.Identity, a.Role, r.AccessFor(q.Name), addr})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (q actorLaunch) run(ready func() error) error {
	team, err := selectPartnerTeam(q.Team)
	if err != nil {
		return err
	}
	r, addr, err := q.resolve(team)
	if err != nil {
		return err
	}
	host, err := open(team.Project)
	if err != nil {
		return err
	}
	def := r.Actors[q.Name]
	return direct.RunActorUI(q.Args, func(ctx context.Context, chat *direct.Chat) error {
		openLease := host.OpenHarness
		if chat.BoardOnly() {
			openLease = host.OpenBoardHarness
		}
		lease, err := openLease(ctx, q.Name, q.Revision, addr, q.Scope, chat.ID)
		if err != nil {
			return err
		}
		defer lease.Close()
		binding := &direct.ActorMessaging{Actor: q.Name, Role: def.Role, Scope: q.Scope, Brief: r.Roles[def.Role].Brief, Tools: lease.Tools(), Valid: func(s string) bool { return runtime.UniqueFields([]byte(s)) }, Call: lease.Call,
			Working: func(b bool) error {
				if b {
					if current, err := team.snapshot(); err != nil || current.Revision != q.Revision {
						return errTeamUnavailable
					}
				}
				return lease.SetWorking(b)
			},
		}
		if err := chat.SetMessaging(binding); err != nil {
			return err
		}
		var dock terminalDock
		defer dock.stop()
		return harnessScreen(lease.Context(), chat, &dock, func(d *harnessView) error {
			if err := d.board.connect(team.Project, q.Name, q.Project, q.Workspace); err != nil {
				return err
			}
			if d.board.client.revision != q.Revision {
				return errTeamUnavailable
			}
			if _, err := d.board.client.BoardSnapshot(addr); err != nil {
				return err
			}
			if err := chat.CheckpointActor(); err != nil {
				return err
			}
			d.actorLease = lease
			d.team = team
			return ready()
		})
	}, q.owner(r, addr), q.Adopt)
}
