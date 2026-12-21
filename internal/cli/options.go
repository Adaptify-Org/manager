package cli

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/project"
	"manager/runtime"
)

// File references and project selection are independent of Actor names.
// Satisfies: F2.1, F2.2.
type options struct {
	startNotice string
	save        bool
	process     string
	viewOptions
	permissionFlags
	live                             bool
	interval                         time.Duration
	count                            int
	detach, plain                    bool
	resume, closeID                  string
	model, account                   string
	by                               string
	since                            time.Duration
	today                            bool
	details, check                   bool
	action                           string
	args                             []string
	file                             string
	name                             string
	json, legacy, foreground, follow bool
	expected                         *uint64
	// agui and commands select events' AG-UI stream and, apart, the
	// command text and send arguments in it.
	agui, commands bool
}

func required(value *string) func(string) error {
	return func(s string) error {
		if s == "" {
			return errors.New("empty value")
		}
		*value = s
		return nil
	}
}

func (o *options) flags(f *flag.FlagSet) {
	f.SetOutput(io.Discard) // main prints the returned error once.
	f.Func("project", "named project", required(&o.name))
	f.Func("p", "named project", required(&o.name))
	f.BoolVar(&o.legacy, "legacy", o.legacy, "address the original unscoped registry")
	f.BoolVar(&o.json, "json", o.json, "machine-readable output")
	f.Func("file", "team file", required(&o.file))
	if o.action == "events" || o.action == "stop" {
		f.Func("request-id", "select an exact task request", required(&o.request))
	}
	if o.action == "events" {
		f.Func("process", "follow one Process through completion", required(&o.process))
		f.BoolVar(&o.agui, "ag-ui", false, "write one request's run as AG-UI events")
		f.BoolVar(&o.commands, "commands", false, "include command text and send arguments in AG-UI events")
	}
	if o.action == "mount" {
		f.BoolVar(&o.save, "save", false, "keep this named mount in the private project config")
	}
	if o.action == "permissions" || o.action == "approve" || o.action == "deny" || o.action == "revoke" {
		f.Func("request-id", "limit to one application request", required(&o.request))
		if o.action == "permissions" {
			f.BoolVar(&o.all, "all", false, "show closed decisions too")
		}
		if o.action == "approve" {
			f.BoolVar(&o.runScope, "run", false, "allow for this Process")
			f.BoolVar(&o.always, "always", false, "preview a permanent grant")
			f.Func("confirm", "confirm a reviewed file", required(&o.confirm))
		}
	}
	if o.action == "session" {
		f.BoolVar(&o.detach, "detach", false, "start a session in the background")
		f.BoolVar(&o.plain, "plain", false, "show text mode without its theme on a terminal")
		f.Func("resume", "attach to a live session", required(&o.resume))
		f.Func("close", "close a detached session", required(&o.closeID))
		f.Func("model", "model for this conversation", func(s string) error {
			if !agent.ValidModel(s) {
				return errors.New("use --model PROVIDER/MODEL, such as anthropic/claude-sonnet-4-5")
			}
			o.model = s
			return nil
		})
		f.Func("account", "account for this conversation", func(s string) error {
			if !driver.ValidName(s) {
				return errors.New("use --account with the name of an account in your connections file")
			}
			o.account = s
			return nil
		})
	}
	if o.action == "ps" || o.action == "inspect" {
		f.BoolVar(&o.check, "check", false, "check capacity, budget and local engine")
	}
	if o.action == "ps" || o.action == "stats" {
		f.Func("filter", "select rows by field=value", o.addFilter)
	}
	if o.action == "stats" {
		f.BoolVar(&o.live, "live", false, "watch current tasks and completions")
		f.Func("interval", "time between samples", func(value string) error {
			d, err := time.ParseDuration(value)
			if err != nil || d < 100*time.Millisecond {
				return errors.New("use a sampling interval of at least 100ms")
			}
			o.interval = d
			return nil
		})
		f.Func("count", "stop after N samples", func(value string) error {
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				return errors.New("use a positive sample count")
			}
			o.count = n
			return nil
		})
		f.Func("by", "group task usage", required(&o.by))
		f.Func("since", "duration or today (midnight UTC)", func(value string) error {
			o.today = value == "today"
			o.since = 0
			if o.today {
				return nil
			}
			d, err := time.ParseDuration(value)
			if err != nil || d <= 0 {
				return errors.New("expected today or a positive duration such as 24h")
			}
			o.since = d
			return nil
		})
		f.BoolVar(&o.details, "details", false, "show individual runs")
	}
	if o.action == "ps" {
		f.BoolVar(&o.all, "a", false, "include archived projects")
		f.BoolVar(&o.all, "all", false, "include archived projects")
		f.BoolVar(&o.details, "details", false, "include Identity and Role")
		f.BoolVar(&o.quiet, "q", false, "only show Process IDs")
		f.BoolVar(&o.quiet, "quiet", false, "only show Process IDs")
	}
	if o.action == "logs" {
		f.BoolVar(&o.follow, "f", false, "follow new lifecycle events")
		f.BoolVar(&o.follow, "follow", false, "follow new lifecycle events")
	} else {
		f.Func("f", "team file", required(&o.file))
	}
	if o.action == "up" {
		f.BoolVar(&o.foreground, "foreground", false, "stop newly launched workers on exit")
	}
	if o.action == "up" || o.action == "apply" || o.action == "plan" {
		f.Func("if-revision", "expected registry revision", func(s string) error {
			n, err := strconv.ParseUint(s, 10, 64)
			o.expected = &n
			return err
		})
	}
}

// Flags before the verb apply to the project. Each verb then handles its
// options. Stop parsing at message text, which may itself begin with a dash.
func parse(args []string) (options, error) {
	var o options
	var compose bool
	for {
		f := flag.NewFlagSet("manager", flag.ContinueOnError)
		o.flags(f)
		if err := f.Parse(args); err != nil {
			return o, err
		}
		args = f.Args()
		if o.action != "" {
			// A target is a name, so flags can follow it. Message and tool
			// arguments are arbitrary text and must stay byte-for-byte intact.
			if o.action != "send" && o.action != "call" {
				var names []string
				for len(args) > 0 {
					names = append(names, args[0])
					if err := f.Parse(args[1:]); err != nil {
						return o, err
					}
					args = f.Args()
				}
				args = names
			}
			break
		}
		if len(args) == 0 || args[0] == "help" {
			return o, flag.ErrHelp
		}
		o.action, args = args[0], args[1:]
		if o.action == "tui" {
			o.action = "center"
		}
		if o.action == "inspect" && !o.json {
			// Existing pipelines consume JSON. An interactive terminal gets
			// the operator view unless the caller explicitly requests JSON.
			info, err := os.Stdout.Stat()
			o.json = err != nil || info.Mode()&os.ModeCharDevice == 0
		}
		if compose {
			switch o.action {
			case "up":
				return o, errors.New("use 'manager up' to start a team")
			case "plan", "check", "config", "apply", "down", "ps", "logs", "restart", "start", "stop":
			default:
				return o, errors.New(usage)
			}
		} else if o.action == "compose" {
			// Allow file selection before the Compose subcommand.
			compose, o.action = true, ""
		}
	}
	if o.legacy && o.name != "" {
		return o, errors.New("choose --legacy or --project")
	}
	switch o.action {
	case "up", "plan", "check", "config", "apply":
		// Names cannot contain a dot. Keep FILE.yaml working for existing scripts.
		hasTargets := o.action == "up" || o.action == "plan"
		if o.file == "" && len(args) > 0 && (!hasTargets || strings.HasSuffix(args[0], ".yaml") || strings.HasSuffix(args[0], ".yml")) {
			o.file, args = args[0], args[1:]
		}
		if !hasTargets && len(args) != 0 {
			return o, errors.New(usage)
		}
	}
	if o.action == "stats" {
		if !o.live && (o.count != 0 || o.interval != 0) {
			return o, errors.New("--interval and --count require stats --live")
		}
		if o.interval == 0 {
			o.interval = time.Second
		}
		switch o.by {
		case "", "actor", "workflow", "request", "connection", "account", "model", "identity", "role", "session":
		default:
			return o, errors.New("use --by actor, workflow, request, connection, account, model, identity, role or session")
		}
		if len(args) > 1 {
			return o, errors.New("use manager stats [ACTOR] [--since 24h] [--filter FIELD=VALUE] [--details] [--json]")
		}
		o.details = o.details || len(args) == 1
	}
	if o.action == "ps" {
		if len(args) != 0 {
			return o, errors.New(usage)
		}
		if o.quiet && o.check {
			return o, errors.New("choose --check or --quiet")
		}
		if o.json && o.quiet {
			return o, errors.New("choose --json or --quiet")
		}
	}
	if o.action == "rename" && (len(args) != 2 || o.legacy || o.file != "" || o.name != "") {
		return o, errors.New("use manager rename PROJECT_NAME_OR_ID DISPLAY_NAME")
	}
	if o.action == "archive" || o.action == "restore" {
		if len(args) != 1 || o.legacy || o.file != "" || o.name != "" {
			return o, errors.New("use manager " + o.action + " PROJECT_NAME_OR_ID")
		}
	}
	if o.action == "daemon" && (o.legacy || o.file != "" || o.name != "") {
		return o, errors.New("daemon manages the entire Manager home")
	}
	if o.action == "center" && len(args) == 0 || o.action == "events" || o.action == "stop" && len(args) == 1 && runtime.ValidProcessID(args[0]) ||
		o.action == "ps" || o.action == "stats" || o.action == "trace" || o.action == "inspect" ||
		o.action == "permissions" || o.action == "approve" || o.action == "deny" || o.action == "revoke" {
		o.global = !compose && !o.legacy && o.file == "" && o.name == ""
	}
	if o.commands && !o.agui || o.agui && (o.request == "" || o.process != "" || o.json || len(args) != 0) {
		return o, errors.New("use manager events --request-id ID --ag-ui [--commands]")
	}
	if o.file == "" {
		o.file = "compose.yaml"
	}
	o.args = args
	return o, nil
}

// Keep existing workers reachable without moving any registry or socket.
func managerHome() (string, error) {
	for _, key := range []string{"MANAGER_HOME", "AGENT_RUNTIME_HOME"} {
		if home := os.Getenv(key); home != "" {
			return home, nil
		}
	}
	base, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	home := filepath.Join(base, ".manager")
	for _, dir := range []string{home, filepath.Join(base, ".agent-runtime")} {
		_, err := os.Stat(filepath.Join(dir, "registry.json"))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return home, nil
}

func (o options) project() (project.Project, error) {
	home, err := managerHome()
	if err != nil {
		return project.Project{}, err
	}
	if o.legacy {
		return project.Project{ID: "legacy", Name: "legacy", Dir: home}, nil
	}
	return project.Resolve(home, o.file, o.name)
}

func open(p project.Project) (*runtime.Host, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	host, err := runtime.Open(p.Dir, exe)
	if err == nil {
		p.RememberName()
	}
	return host, err
}
