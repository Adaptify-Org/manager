// implements Manager.select, Manager.plan, Manager.run, Manager.candidate, Manager.show, Manager.login, Manager.session

// Package cli interprets Manager commands and presents project state.
// Satisfies: F1.5, F1.6, F2.1, F2.3, F2.4, F2.7, F2.8, F2.11, F2.12, F2.13, F2.14, F2.15.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"manager/agent"
	"manager/internal/direct"
	"manager/runtime"
)

// Release packages set the version at link time.
var version = "dev"

const usage = `Manager registers Actors and runs their Processes.

Everyday
  manager                                      personal task tree · isolated root workspaces
  manager tasks                                same tree in this directory
  manager windows                              list persistent windows here
  manager attach [ID]                          reconnect here · Ctrl-b d detaches
  manager tui [options]                        partner chat here · Tab for command center
  manager -c | --resume ID                     resume a matching chat here
  manager [--chatgpt | --claude | --model ID | --chat-only]
  manager versions [add ABSOLUTE_PATH SHA256]  list or enroll a verified local release
  manager install | rollback                  latest or previous local release
  manager auto-update on|off|status             idle partner restarts after local installs
  manager actor open TEAM ACTOR (--shell | --board-only) (--chatgpt | --claude | --provider PROTOCOL) [--detach]
  manager actor attach TEAM [ACTOR]             return to running Actor windows
  manager actor listen TEAM ACTOR --from PEER[,PEER] --turns N --for 1h [--allow-shell]
  manager actor standby TEAM ACTOR --goal ID@REV --from PEER --for 1h --board-only --provider PROTOCOL --model ID
  manager actor pause TEAM ACTOR               revoke automatic Board turns
  manager harness [options]                     same partner, also supports scripts
  manager up [-f FILE] [--foreground] [ACTOR ...]
  manager run ACTOR --json
  manager candidate CANDIDATE FILE
  manager shell ACTOR PROJECT
  manager api ACTOR
  manager center [ACTOR PROJECT WORKSPACE_ID]   interactive command center
  manager -p TEAM center ACTOR [WORK_PROJECT]   open partner chat
  manager -p TEAM board ACTOR PROJECT shared pin  show this shared Board here by default
  manager board unpin                            clear the directory preference
  manager board ACTOR PROJECT WORKSPACE_ID [needs | need SCOPE | answer ID | resolve ID] [--json]
  manager board ACTOR PROJECT WORKSPACE_ID [goals | goal SCOPE | park ID | reopen ID | done ID | forget ID] [--json]
    need, answer and goal read one line from stdin
  manager session ACTOR [--detach | --resume ID | --close ID] [--json | --plain] [--model M] [--account A]
  manager down
  manager ps [-a] [--check] [--details] [-q | --json] [--filter FIELD=VALUE]
  manager rename PROJECT_NAME_OR_ID DISPLAY_NAME
  manager archive|restore PROJECT_NAME_OR_ID
  manager daemon [start|status|stop] [--json]
  manager stats [ACTOR] [--live] [--by FIELD] [--since 24h] [--filter FIELD=VALUE] [--details] [--json]
  manager trace REQUEST_OR_PROCESS_ID [--json]
  manager logs [-f] [ACTOR]
  manager events [--process ID | --request-id ID] [--json]
  manager events --request-id ID --ag-ui [--commands]
  manager mount ACTOR [VOLUME:/target:ro [--save]] [--json]
  manager unmount ACTOR /target
  manager permissions [--all] [--request-id ID] [--json]
  manager approve ID [--run | --always [--confirm HASH]]
  manager deny|revoke ID
  manager start|stop|restart|done ACTOR
  manager stop PROCESS_ID [--request-id ID] [--json]

Preview and inspect
  manager compose ps
  manager plan [-f FILE] [ACTOR ...]
  manager config [-f FILE]
  manager inspect [PROJECT/]ACTOR [--check] [--json]
  manager history ACTOR
  manager list
  manager --version

Definitions and tools
  manager compose check|config|apply [FILE]
  manager connection path
  manager connection check ACTOR
  manager connection login ACCOUNT
  manager actor|role|identity|network|process [list | inspect NAME]
  manager send ACTOR TEXT
  manager skill ACTOR NAME
  manager call ACTOR SERVICE.TOOL TEXT
  manager mcp ACTOR

Across this Manager home
  ps groups Actors by project. Filter by status=online, ready, blocked or
  starting for model state, working or idle for activity. Use -q for live
  Process IDs or --details for identities and roles.
  --check verifies local readiness without sending a task or testing quota.
  rename sets a display name. Keep the original key for -p.
  archive hides a project after you stop workers and close sessions.
  Use ps -a to include archived projects.
  stats ranks Actors by reported tokens. Name an Actor for individual runs.
  Use --by actor, workflow, request, connection, account, model, identity, role or session.
  Use --since today for the UTC budget day or --since 24h for a rolling day.
  stats --live watches active tasks and completions until Ctrl-C. Set --since
  for a history window, --interval 1s for refresh or --count N to stop.
  trace shows a request, delegated tasks, reported tokens and context sizes.
  events follows active and new Processes. Select one to replay it and exit at completion.
  stop PROCESS_ID targets an exact Process. stop ACTOR stays local to one project.
  ps and stats accept --filter with project, project_id, actor, identity, role,
  driver, process or status. For stats also use model, connection, from,
  parent_id, request_id or session.

One project
  start ACTOR keeps Docker Agent online according to the Actor's strategy.
  done ACTOR releases an on-demand Agent after the assignment ends.
  api ACTOR serves a trusted application over MCP stdio for one Actor.
  session ACTOR in text mode shows each shell command a recorded run starts,
  its exit and a meter line after every turn that ran, on standard error.
  Ctrl-C ends the running turn, or the session when none runs, as the end
  of input does. A second Ctrl-C during a turn kills the engine, Manager's
  tool server and each running command's process group, says what it
  killed and ends Manager. With --resume the turn runs in the detached
  session, and Ctrl-C names the manager stop command that stops it.
  --model and --account choose for it. On a terminal it draws a theme in
  the terminal's colours unless NO_COLOR is set, TERM is dumb or --plain
  is given. It is the only way to talk to an Actor with a host shell.
  compose ps shows the current team, including idle Actors.
  Use -f FILE for its directory, -p NAME for a shared named project or
  --legacy for the original registry. These also limit ps, stats, trace, events and stop.
  Other commands default to the directory of compose.yaml.

Use --if-revision N on plan, apply or up for conditional changes.`

func printStart(proc runtime.Process) {
	state := proc.Status
	if proc.Resident() && state == "running" {
		state = "online"
	}
	fmt.Println(proc.Actor, proc.ID, state)
}

func output(value any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func interrupt() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func (o options) compose() error {
	c, err := agent.Load(o.file)
	if err != nil {
		return err
	}
	switch o.action {
	case "check":
		fmt.Printf("valid: %d roles, %d identities, %d actors, %d starts\n", len(c.Roles), len(c.Identities), len(c.Actors), len(c.Start))
		return nil
	case "config":
		return output(c)
	}
	c.Start, err = c.Select(o.args)
	if err != nil {
		return err
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	if o.action == "plan" {
		r, err := runtime.Read(p.Dir)
		if err != nil {
			return err
		}
		plan, problem := r.Plan(c, o.expected)
		if o.json {
			err = output(struct {
				Project string `json:"project"`
				runtime.Preview
			}{p.Name, plan})
		} else {
			printPlan(p.Name, plan)
		}
		return errors.Join(err, problem)
	}
	host, err := open(p)
	if err != nil {
		return err
	}
	if o.action == "apply" {
		rev, err := host.Apply(c, o.expected)
		if err != nil {
			return err
		}
		return output(map[string]uint64{"revision": rev})
	}
	ctx, cancel := interrupt()
	defer cancel()
	processes, owned, err := host.UpTracking(c, o.expected)
	if o.json {
		err = errors.Join(err, output(processes))
	} else {
		for _, proc := range processes {
			printStart(proc)
		}
	}
	if !o.foreground || len(owned) == 0 {
		return err
	}
	if err == nil {
		<-ctx.Done()
	}
	for _, proc := range owned {
		err = errors.Join(err, host.StopProcess(proc.Actor, proc.ID))
	}
	return err
}

func interactiveTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// Keep project flags (especially -p TEAM) with the operator CLI. Only the
// interactive shortcuts below route to the partner; harness owns piped tasks.
func partnerArgs(args []string) ([]string, bool) {
	if len(args) == 0 {
		return nil, false
	}
	if args[0] == "tui" {
		if len(args) == 1 {
			return nil, true
		}
		name, _, _ := strings.Cut(args[1], "=")
		switch strings.TrimLeft(name, "-") {
		case "p", "project", "f", "file", "legacy", "json":
			return nil, false
		}
		if strings.HasPrefix(name, "-") {
			return args[1:], true
		}
		return nil, false
	}
	name, _, _ := strings.Cut(args[0], "=")
	switch name {
	case "-c", "--continue", "--resume", "--chatgpt", "--claude", "--model", "--provider", "--chat-only", "--shell", "--setup", "--ephemeral":
		return args, true
	}
	return nil, false
}

// Run dispatches one command using the arguments after the executable name.
func Run(args []string) error {
	if len(args) == 2 && args[0] == "__work_window" {
		return runWorkWindow(args[1])
	}
	if len(args) > 0 && (args[0] == "windows" || args[0] == "attach") {
		return workWindows(args)
	}
	if interactiveTerminal() {
		if kind := workWindowKind(args); kind != "" {
			return startWorkWindow(kind, args)
		}
	}
	return runCLI(args)
}

func runCLI(args []string) error {
	if len(args) == 0 && interactiveTerminal() {
		return taskTreeUI(nil)
	}
	if len(args) > 0 && args[0] == "tasks" {
		return taskTreeUI(args[1:])
	}
	if len(args) > 0 && args[0] == "__task_partner" {
		return taskPartner(args[1:])
	}
	if len(args) == 1 && args[0] == "__actor_standby" {
		return runStandby()
	}
	if len(args) == 2 && args[0] == "__actor_window" {
		return runActorWindow(args[1])
	}
	if len(args) >= 2 && args[0] == "actor" && (args[1] == "open" || args[1] == "attach" || args[1] == "listen" || args[1] == "standby" || args[1] == "pause") {
		return actorCommand(args[1:])
	}
	if len(args) > 0 && args[0] == terminalUICommand {
		return runTabUI(args[1:])
	}
	if len(args) > 0 && (args[0] == "versions" || args[0] == "rollback" || args[0] == "install") {
		return versionsCommand(args)
	}
	if len(args) > 0 && args[0] == "auto-update" {
		return autoUpdateCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "harness" {
		return runPartner(args[1:])
	}
	if partner, ok := partnerArgs(args); ok && interactiveTerminal() {
		err := runPartner(partner)
		if len(partner) == 0 && errors.Is(err, direct.ErrNoProvider) {
			o, _ := parse([]string{"center"})
			o.startNotice = "No partner configured · manager --chatgpt or set Manager provider variables"
			return o.center()
		}
		return err
	}
	if len(args) > 1 && args[0] == "__center_reload" {
		return reloadedCenter(args[1:])
	}
	if len(args) == 1 && args[0] == "__daemon" {
		return serveDaemon()
	}
	if len(args) == 3 && args[0] == "__session" {
		return serveSession(args[1], args[2])
	}
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("manager", version)
		return nil
	}
	o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Println(usage)
		return nil
	}
	if err != nil {
		return err
	}
	switch o.action {
	case "api":
		return o.api()
	case "center":
		return o.center()
	case "board":
		return o.board()
	case "shell":
		return o.shell()
	case "mount", "unmount":
		return o.mount()
	case "permissions", "approve", "deny", "revoke":
		return o.permissions()
	case "rename":
		return o.rename()
	case "inspect":
		return o.inspect()
	case "archive", "restore":
		return o.archive()
	case "daemon":
		return o.daemon()
	case "session":
		return o.session()
	case "connection", "run":
		return o.task()
	case "candidate":
		return o.candidate()
	case "check", "config", "apply", "plan", "up":
		return o.compose()
	case "ps":
		return o.ps()
	case "stats":
		return o.stats()
	case "trace":
		return o.trace()
	case "events", "logs":
		if o.agui {
			return o.followRun()
		}
		return o.logs()
	case "list", "history", "actor", "role", "identity", "network", "process":
		return o.show()
	}
	count, ok := map[string]int{"start": 1, "restart": 1, "done": 1, "stop": 1, "down": 0, "send": 2, "skill": 2, "call": 3, "mcp": 1}[o.action]
	if !ok || len(o.args) < count || (len(o.args) > count && o.action != "send" && o.action != "call") {
		return errors.New(usage)
	}
	if o.action == "stop" && (runtime.ValidProcessID(o.args[0]) || o.request != "") {
		return o.stopID(o.args[0])
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	host, err := open(p)
	if err != nil {
		return err
	}
	if o.action == "down" {
		stopped, err := host.Down()
		if o.json {
			return errors.Join(err, output(stopped))
		}
		fmt.Printf("Project %s  %d stopped, registrations preserved\n", p.Name, len(stopped))
		return err
	}
	name := o.args[0]
	var response string
	switch o.action {
	case "start", "restart":
		launch := host.Start
		if o.action == "restart" {
			launch = host.Restart
		}
		proc, err := launch(name)
		if err != nil {
			return err
		}
		if o.json {
			return output(proc)
		}
		printStart(proc)
		return nil
	case "done":
		return host.Done(name)
	case "stop":
		return host.Stop(name)
	case "mcp":
		ctx, cancel := interrupt()
		defer cancel()
		return host.ServeMCP(ctx, name, "")
	case "send":
		response, err = host.Send(name, strings.Join(o.args[1:], " "))
	case "skill":
		response, err = host.Skill(name, o.args[1])
	case "call":
		response, err = host.Call(name, o.args[1], strings.Join(o.args[2:], " "))
	}
	if err != nil {
		return err
	}
	fmt.Println(response)
	return nil
}
