// Package direct runs a personal model session with optional live Bash or
// a separate, isolated Git copy. It does not grant capabilities to Actors.
// Satisfies: S2.7.6.
package direct

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/term"

	"manager/internal/harness"
	"manager/internal/project"
	"manager/internal/provider"
	"manager/internal/shell"
)

type options struct {
	task                                                *TaskLease
	freshTask                                           bool
	owner, adopt                                        string
	shellTimeout                                        int
	providerSet                                         bool
	planBinding                                         string
	saveRunner                                          *runnerChoice
	action, effort                                      string
	args                                                []string
	fork, yes, trace                                    bool
	protocol                                            string
	repo, branch, patch, catalog, prompt, resume, model string
	compact, latest, ephemeral, stream, shell, chatOnly bool
	setup, verbose, plain, classic, autoCompact         bool
	terminal                                            Terminal
}

// ErrNoProvider lets an unconfigured interactive launch still open the dashboard.
var ErrNoProvider = errors.New("set MANAGER_BASE_URL, MANAGER_API_KEY and MANAGER_MODEL or use --chatgpt")

// Run is the opt-in direct chat; it does not select or mutate an Actor.
func Run(args []string) error { return RunUI(args, nil) }

// RunUI uses Manager's terminal only for interactive chat, never for pipes or -p.
func RunUI(args []string, terminal Terminal) error { return runUI(args, terminal, "", "", nil, false) }

// RunActorUI selects a separate saved history. Only the operator's launch
// can supply a binding, never a saved chat, model message or project file.
func RunActorUI(args []string, terminal Terminal, owner, adopt string) error {
	if terminal == nil || owner == "" || adopt != "" && !sessionID.MatchString(adopt) {
		return errors.New("expected an Actor binding and optional full session ID")
	}
	return runUI(args, terminal, owner, adopt, nil, false)
}

func runUI(args []string, terminal Terminal, owner, adopt string, task *TaskLease, fresh bool) error {
	if owner == "" && len(args) == 1 {
		switch args[0] {
		case "login", "logout", "status":
			return chatGPTAction(args[0], os.Stdout)
		}
	}
	flagset := flag.NewFlagSet("manager harness", flag.ContinueOnError)
	flagset.Usage = func() {
		fmt.Fprintln(flagset.Output(), "manager harness [options] · personal task chat, separate from registered actors")
		fmt.Fprintln(flagset.Output(), "New saved interactive chats start a private task (committed HEAD or blank). Bash runs as you. Use /model ID, /context or /quit.")
		fmt.Fprintln(flagset.Output(), "ChatGPT: manager harness --chatgpt | manager harness login | status | logout")
		fmt.Fprintln(flagset.Output(), "Local: manager harness sessions | export [flags] ID | delete --yes [flags] FULL_ID | trace [flags] ID")
		fmt.Fprintln(flagset.Output(), "Use --shell for live session history. Discover models with manager harness models.")
		flagset.PrintDefaults()
	}
	o := options{owner: owner, adopt: adopt, task: task, freshTask: fresh}
	claude := flagset.Bool("claude", false, "use the installed Claude Code client with a Pro/Max subscription (sonnet, opus, haiku, fable or a full claude-… model ID)")
	plan := flagset.Bool("chatgpt", false, "use Manager’s ChatGPT sign-in directly (gpt-6.3-astra, high effort by default)")
	if len(args) > 0 {
		switch args[0] {
		case "sessions", "export", "delete", "trace", "models":
			o.action = args[0]
			args = args[1:]
		}
	}
	flagset.BoolVar(&o.yes, "yes", false, "confirm deleting an exact session ID")
	flagset.BoolVar(&o.fork, "fork", false, "continue a copy with -c or --resume (live/chat only)")
	flagset.BoolVar(&o.trace, "trace", false, "save sensitive model request and response traces privately (GoHand)")
	flagset.StringVar(&o.effort, "effort", "", "request reasoning effort (model-dependent): "+strings.Join(EffortLevels(), ", "))
	flagset.StringVar(&o.protocol, "provider", "openai-chat", "connection: openai-chat, openai-responses, anthropic, chatgpt, claude-code")
	o.terminal = terminal
	flagset.BoolVar(&o.classic, "classic", false, "start a session using the previous single-call runtime")
	flagset.BoolVar(&o.autoCompact, "auto-compact", false, "enable GoHand automatic compaction (extra model calls)")
	flagset.BoolVar(&o.plain, "plain", false, "use line-based interactive chat instead of the full-screen TUI")
	flagset.BoolVar(&o.verbose, "verbose", false, "show raw shell commands and successful exit codes while chatting")
	flagset.BoolVar(&o.setup, "setup", false, "choose model and shell access again for this folder")
	flagset.IntVar(&o.shellTimeout, "shell-timeout-s", 0, "per-command limit in seconds for one-shot --shell --ephemeral -p (default 120, maximum 900; above 300 applies only when a command asks with timeout_s)")
	flagset.BoolVar(&o.shell, "shell", false, "authorize live Bash as your user and include local AGENTS.md")
	flagset.BoolVar(&o.chatOnly, "chat-only", false, "chat without a shell or a shell prompt")
	flagset.StringVar(&o.repo, "repo", "", "optional isolated Git copy (macOS; use with -branch)")
	flagset.StringVar(&o.branch, "branch", "", "committed local branch")
	flagset.StringVar(&o.patch, "patch", "", "new file for the private diff on exit")
	flagset.BoolVar(&o.compact, "compact", true, "allow the model to shorten replay")
	flagset.StringVar(&o.catalog, "model-catalog", "", "local model catalog for window estimate")
	flagset.StringVar(&o.model, "model", "", "choose the model for this session on the configured endpoint")
	flagset.StringVar(&o.prompt, "p", "", "run one task; - reads the whole task from stdin")
	flagset.StringVar(&o.prompt, "print", "", "same as -p")
	flagset.BoolVar(&o.latest, "c", false, "continue the latest session here with the same workspace flags")
	flagset.BoolVar(&o.latest, "continue", false, "same as -c")
	flagset.StringVar(&o.resume, "resume", "", "resume a session by ID or unique prefix")
	flagset.BoolVar(&o.ephemeral, "ephemeral", false, "do not save a transcript or retain a workspace")
	flagset.BoolVar(&o.stream, "stream", true, "stream interactive replies")
	if err := flagset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	flagset.Visit(func(f *flag.Flag) {
		if f.Name == "provider" {
			o.providerSet = true
		}
	})
	if *claude {
		if o.providerSet || *plan {
			return errors.New("choose only one of --claude, --chatgpt and --provider")
		}
		o.protocol = claudeProtocol
	}
	if *plan {
		if o.providerSet {
			return errors.New("choose --chatgpt or --provider, not both")
		}
		o.protocol = "chatgpt"
	}
	o.args = flagset.Args()
	if flagset.NArg() != 0 && o.action == "" {
		return errors.New("manager harness reads prompts from stdin, not arguments")
	}
	return o.run()
}

type conversation struct {
	classicRouteID string // ephemeral Classic chats only
	messaging      *ActorMessaging
	bindingBase    string
	launch         options
	actorStatus    func(context.Context) (string, error)
	pane           func(context.Context, string) (string, error)
	paneWrite      bool
	switchTo       func(string, sessionAction) error
	gateway        *preferences
	undo           *undoLog
	cwd            string
	skills         []Skill
	pending        func() []string
	requestAbort   func(func()) bool
	*harness.Harness
	session                          *session
	engine                           *engine
	shellDescription, transcriptPath string
	terminal                         Terminal
	modelID                          string
	report                           func(Update)
	verbose                          bool
	live                             bool
	streaming, interactive           bool
	prompt                           string
}

func (o options) run() (result error) {
	if o.protocol == "" {
		o.protocol = "openai-chat"
	}
	if o.owner != "" && (o.shell == o.chatOnly || o.setup || o.action != "" || o.plain || o.classic || o.ephemeral || o.prompt != "" || o.repo != "" || o.fork || o.adopt != "" && (!o.shell || o.latest || o.resume != "") || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd()))) {
		return errors.New("Actor requires interactive --shell or --board-only; use --adopt FULL_ID, --resume ID or -c separately")
	}
	if o.shellTimeout != 0 && (o.shellTimeout < 1 || o.shellTimeout > 900 || !o.shell || !o.ephemeral || o.prompt == "" || o.classic || o.protocol == claudeProtocol) {
		return errors.New("--shell-timeout-s requires 1–900 seconds and one-shot GoHand --shell --ephemeral -p")
	}
	if o.protocol == claudeProtocol {
		if o.setup || !o.claudeOptions() {
			return errors.New("Claude Code supports live and chat-only sessions without Classic, trace, compaction or catalog overrides")
		}
		if o.effort != "" && !slices.Contains(claudeEfforts, o.effort) {
			return errClaudeEffort
		}
	} else if o.protocol != "openai-chat" {
		if o.protocol != "openai-responses" && o.protocol != "anthropic" && o.protocol != "chatgpt" {
			return errors.New("unknown --provider")
		}
		if o.classic || o.setup {
			return errors.New("--classic and --setup require openai-chat")
		}
		if o.protocol != "chatgpt" && (o.action == "" || o.action == "models") && (os.Getenv("MANAGER_BASE_URL") == "" || os.Getenv("MANAGER_API_KEY") == "") {
			return errors.New("set MANAGER_BASE_URL and MANAGER_API_KEY explicitly for this protocol")
		}
	}
	if o.fork && (o.repo != "" || (!o.latest && o.resume == "")) {
		return errors.New("--fork requires -c or --resume in live or chat-only mode")
	}
	if o.trace && o.ephemeral {
		return errors.New("tracing requires a saved session")
	}
	if o.effort != "" && !slices.Contains(EffortLevels(), o.effort) {
		return errors.New("invalid reasoning effort")
	}
	if o.effort != "" && o.protocol == "anthropic" {
		return errors.New("--effort is supported for OpenAI Chat, Responses and Claude Code only")
	}
	if o.shell && o.chatOnly || o.repo != "" && (o.shell || o.chatOnly) {
		return errors.New("choose only one of --shell, --chat-only and --repo")
	}
	if (o.repo == "") != (o.branch == "") || o.repo == "" && o.patch != "" {
		return errors.New("use -repo and -branch together for a private copy")
	}
	if o.ephemeral && (o.latest || o.resume != "") || o.latest && o.resume != "" {
		return errors.New("choose only one of -c, --resume and --ephemeral")
	}
	if o.repo != "" {
		abs, err := filepath.Abs(o.repo)
		if err != nil {
			return err
		}
		o.repo, err = filepath.EvalSymlinks(abs)
		if err != nil {
			return err
		}
	}
	if o.action != "" && (o.prompt != "" || o.resume != "" || o.latest || o.fork || o.trace || o.setup || o.ephemeral) {
		return errors.New("choose a session operation or a chat, not both")
	}
	if o.action != "" && o.action != "models" {
		return o.library(o.args, os.Stdout)
	}
	if o.action == "models" && len(o.args) > 0 {
		return errors.New("models takes no arguments")
	}
	if o.prompt == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20+1))
		if err != nil {
			return err
		}
		if len(b) > 4<<20 || strings.TrimSpace(string(b)) == "" {
			return errors.New("expected a nonempty task up to 4 MiB")
		}
		o.prompt = string(b)
	}
	interactive := o.prompt == "" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	c := conversation{verbose: o.verbose, Harness: &harness.Harness{Boundaries: harness.Boundaries{MaxToolCalls: 1, AllowCompact: o.compact}}, interactive: interactive, streaming: interactive && o.stream, prompt: o.prompt}
	if interactive && !o.plain {
		c.terminal = o.terminal
	}
	if o.task != nil && (!interactive || c.terminal == nil || o.shell == o.chatOnly || o.owner != "") {
		return errors.New("task work needs an interactive personal terminal")
	}
	if o.setup && (!interactive || o.ephemeral || o.shell || o.chatOnly || o.repo != "" || o.model != "") {
		return errors.New("use manager harness --setup in a terminal without overrides")
	}
	var prefs preferences
	if interactive && !o.ephemeral {
		var err error
		prefs, err = loadPreferences(o.setup)
		if err != nil {
			return err
		}
		// A task with a remembered gateway model still needs the validated
		// connection from its launch folder, never its shell trust.
		if o.task != nil && o.providerSet && o.protocol == "openai-chat" && !explicitAPI() && !o.task.folder {
			if err := o.task.inheritRunner(&prefs, &runnerChoice{}); err != nil {
				return err
			}
		}
		if canceled, err := o.chooseRunner(&prefs, os.Stdin, os.Stdout); err != nil || canceled {
			return err
		}
	}
	var base, key, id string
	if o.protocol == claudeProtocol {
		if !o.claudeOptions() {
			return errors.New("Claude Code does not support these overrides")
		}
		// A saved folder choice selects Claude after the flag checks above.
		if o.effort != "" && !slices.Contains(claudeEfforts, o.effort) {
			return errClaudeEffort
		}
		if explicitAPI() {
			return errors.New("unset MANAGER_BASE_URL, MANAGER_API_KEY and MANAGER_MODEL for Claude Code")
		}
		if o.action == "models" {
			fmt.Println(strings.Join(claudeCatalog(context.Background()), "\n"))
			return nil
		}
		id = o.model
		if id == "" {
			id = "sonnet"
		}
		if !claudeModel(id) {
			return errClaudeModel
		}
		var err error
		base, key, err = claudeIdentity(context.Background())
		if err != nil {
			return err
		}
		binding := fingerprint(prefs.dir, claudeProtocol, key)
		if o.planBinding != "" && o.planBinding != binding {
			return errClaudeAccount
		}
		if o.setup || o.task != nil && o.planBinding == "" {
			o.saveRunner = &runnerChoice{claudeProtocol, binding}
		}
		fmt.Fprintln(os.Stderr, claudeNotice)
	} else if o.protocol == "chatgpt" {
		if explicitAPI() {
			return errors.New("unset MANAGER_BASE_URL, MANAGER_API_KEY and MANAGER_MODEL for ChatGPT; use --model ID")
		}
		account, err := chatGPTIdentity()
		if err != nil {
			return err
		}
		if o.planBinding != "" && account != o.planBinding {
			return errors.New("ChatGPT account changed; run manager --setup")
		}
		if account == "" && interactive && o.action == "" && !o.ephemeral && o.owner == "" {
			if err := chatGPTAction("login", os.Stdout); err != nil {
				return err
			}
			account, err = chatGPTIdentity()
			if err != nil {
				return err
			}
		}
		if account == "" {
			return errors.New("not signed in; run manager harness login")
		}
		if o.action == "models" {
			list, err := chatGPTModels(context.Background(), account)
			if err != nil {
				return err
			}
			for _, m := range list {
				fmt.Println(m)
			}
			return nil
		}
		base, key, id = chatGPTBase, account, o.model
		if id == "" {
			id = planModel
		}
		if o.effort == "" {
			o.effort = "high"
		}
		if interactive {
			fmt.Fprintf(os.Stdout, "ChatGPT · Manager sign-in %s · OpenAI Responses\n", account[:8])
		}
	} else {
		if o.action == "models" {
			return o.models(prefs, interactive)
		}
		var canceled bool
		base, key, id, canceled = prefs.connection(os.Stdin, os.Stdout, interactive, o.model)
		if canceled {
			return nil
		}
	}

	if interactive && base == "" && key == "" && id == "" {
		return ErrNoProvider
	}
	if id != "" && !validModelID(id) {
		return errors.New("invalid model ID")
	}
	lookup, estimate, err := o.modelWindow(base, key, id)
	if err != nil {
		return err
	}
	bindingBase := o.bindingBase(base)
	if o.protocol == "anthropic" {
		base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if interactive {
		fmt.Fprintf(os.Stdout, "Model: %s\n", display(id))
	}
	personal := o.personalTask(interactive)
	if interactive && !o.chatOnly && !o.shell && o.repo == "" {
		if personal && !o.latest && o.resume == "" {
			o.shell = newTaskPrompt()
		} else {
			o.shell = prefs.chooseShell(os.Stdin, os.Stdout, cwd, bindingBase, key, id)
		}
	}
	var store *TreeStore
	if personal {
		store, err = OpenTree()
		if err != nil {
			return err
		}
		if err = o.beginTask(context.Background(), store, id); err != nil {
			return err
		}
		if l := o.task; l != nil {
			l.standalone = true
			defer l.Close()
			restore, err := l.enter()
			if err != nil {
				return err
			}
			defer func() { result = errors.Join(result, restore()) }()
			cwd = l.workspace()
			defer func() {
				if c.launch.task != nil {
					result = errors.Join(result, l.finishWork(c.undo))
				}
			}()
		}
	}
	if !o.ephemeral {
		// Never bring a chat-only transcript into a shell-enabled conversation.
		if o.task != nil && o.resume == "" {
			o.latest = !o.freshTask && !o.task.standalone && !o.task.folder
		}
		s, err := openSession(o.scope(), o.branch, o.resume, o.latest)
		if o.task != nil && o.latest && errors.Is(err, errNoSavedSession) {
			o.latest = false
			s, err = openSession(o.scope(), o.branch, "", false)
		}
		if err != nil {
			return err
		}
		c.session = s
		defer func() { c.session.close() }()
		if err := c.session.bind(c.Harness, bindingBase, key, id); err != nil {
			return err
		}
		if personal && o.task == nil {
			// Only after verifying the exact original account, model and history.
			l, err := store.originalTask(context.Background(), o, id, s)
			if err != nil {
				return err
			}
			l.standalone = true
			o.task = l
			defer l.Close()
			defer func() {
				if c.launch.task != nil {
					result = errors.Join(result, l.finishWork(c.undo))
				}
			}()
		}
		if o.task != nil && o.task.folder && s.committed {
			link, err := s.originalLink()
			if err != nil {
				return err
			}
			if *link != o.task.id {
				return errTreeChanged
			}
		}
		s.followTask(o)
		if o.adopt != "" {
			if err := c.adoptSession(o, bindingBase, key, id); err != nil {
				return err
			}
		}
	}
	c.configureSwitch(o, bindingBase, key)
	if o.protocol == "openai-chat" && interactive && !o.ephemeral && o.model == "" && os.Getenv("MANAGER_BASE_URL") == "" {
		c.gateway = &prefs
	}
	c.modelID = id
	classic := o.classic
	if o.latest || o.resume != "" {
		classic = c.session.saved.Engine == nil
		if !classic && o.classic {
			return errors.New("this session uses GoHand; resume without --classic")
		}
	}

	if classic && o.protocol == claudeProtocol {
		return errors.New("not a Claude Code chat")
	}
	if classic && o.protocol == "chatgpt" {
		return errors.New("ChatGPT sessions require GoHand")
	}
	if classic && (o.trace || o.effort != "") {
		return errors.New("tracing and effort require a GoHand session")
	}
	if o.autoCompact && (classic || !o.compact) {
		return errors.New("automatic compaction requires GoHand with context editing enabled")
	}
	if classic {
		var emit func(string)
		if c.streaming {
			emit = c.stream
		}
		promptKey, sessionHeader := cacheRouting(base, key, id)
		model, err := provider.ChatStreamRouted(base, key, id, emit, provider.ChatRouting{PromptKey: promptKey, SessionHeader: sessionHeader, ID: c.classicRoutingID})
		if err != nil {
			return err
		}
		c.Model = func(ctx context.Context, r harness.Request) (harness.Decision, error) {
			d, err := model(ctx, r)
			if err == nil && d.Tokens.Window == 0 && estimate > 0 {
				d.Tokens.Window = estimate
				d.Tokens.EstimatedWindow = true
			}
			return d, err
		}
		c.observeModel()
	} else {
		state := new(engineState)
		if c.session != nil {
			if c.session.saved.Engine == nil {
				c.session.saved.Engine = state
			} else {
				state = c.session.saved.Engine
			}
		}
		c.engine = &engine{effort: o.effort, trace: o.trace, protocol: o.protocol, base: base, key: key, lookup: lookup, estimate: estimate, state: state, auto: o.autoCompact, fallback: o.compact}
	}
	if o.fork {
		if err := c.switchSession("", true); err != nil {
			return err
		}
	}
	if c.session != nil && o.task != nil && c.terminal == nil {
		fmt.Fprintf(os.Stderr, "Task %s · session %s · -c to resume\n", o.task.id, c.session.id)
	}
	if c.session != nil && o.task == nil {
		fmt.Fprintf(os.Stderr, "Session %s · -c to resume\n", c.session.id)
	}
	if err := prefs.save(); err != nil {
		return err
	}
	if err := o.saveRunner.save(prefs.dir); err != nil {
		return err
	}
	ctx := context.Background()
	if !interactive {
		parent, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		ctx = parent
		unblock := context.AfterFunc(ctx, func() { _ = os.Stdin.Close() })
		defer unblock()
	}
	if len(c.Context) > 0 && interactive && c.terminal == nil {
		last := c.Context[len(c.Context)-1]
		fmt.Printf("Resumed %d exchanges\nYou: %s\n%s\n", len(c.Context), display(last.Prompt), display(last.Answer))
	}
	if o.shell {
		fmt.Fprintf(os.Stderr, "Live shell · %q · edits are immediate\n", cwd)
		return c.local(ctx, cwd, os.Stdin, os.Stdout)
	}
	if o.repo == "" {
		if o.owner != "" {
			// No call to local(): no shell, workspace instructions, skills or images.
			c.Boundaries.MaxToolCalls = 12
		} else if interactive {
			fmt.Fprintln(os.Stdout, "Chat only · no shell")
		}
		return c.chat(ctx, os.Stdin, os.Stdout)
	}
	return c.develop(ctx, o.repo, o.branch, o.patch, os.Stdin, os.Stdout)
}

func (c *conversation) develop(ctx context.Context, source, branch, patch string, in io.Reader, out io.Writer) error {
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	checkout := shell.Checkout{Root: source, Branch: branch, Go: runtime.GOROOT()}
	if !checkout.Valid() {
		return errors.New("development requires macOS and a valid checkout and Go toolchain")
	}
	var home string
	if c.session != nil {
		home = c.session.dir
	} else {
		dir, err := os.MkdirTemp("", "manager-harness-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		home, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
	}
	config := shell.Config{Persist: true, Checkout: checkout}.Bind(home, [32]byte{1})
	if c.session != nil && len(c.Context) > 0 && project.CheckHome(filepath.Join(home, "workspaces", config.Binding()+".dev")) != nil {
		return errors.New("saved workspace missing or unsafe; not recreating it")
	}
	var file *os.File
	if patch != "" {
		file, err = os.OpenFile(patch, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
	}
	s := shell.NewSession(false)
	defer s.Close()
	if got, err := s.Run(ctx, config, "git rev-parse --verify HEAD"); err != nil || !strings.HasPrefix(got, "exit=0\n") {
		return errors.New("cannot open isolated checkout")
	}
	fmt.Fprintln(os.Stderr, "Private copy · shell outputs go to your model · /quit exports the diff")
	c.Boundaries.MaxToolCalls = 12
	c.attachShell(filepath.Join(home, "workspaces", config.Binding()+".dev"), "../transcript.json", "/bin/sh scripts in an offline private Git copy.", func(ctx context.Context, script string) (string, error) { return s.Run(ctx, config, script) })
	chatErr := c.chat(ctx, in, out)
	s.Close()
	// Keep edits reviewable even if a later request failed or was cancelled.
	change, err := config.Capture(context.WithoutCancel(ctx))
	if err != nil {
		return errors.Join(chatErr, err)
	}
	diff, err := change.Preview()
	if err != nil {
		return errors.Join(chatErr, err)
	}
	if file != nil {
		_, err = file.Write(diff)
		if err == nil {
			err = file.Sync()
		}
	} else if len(diff) > 0 {
		if c.prompt != "" {
			out = os.Stderr
		}
		_, err = fmt.Fprint(out, display(string(diff)))
	}
	return errors.Join(chatErr, err)
}

func (c *conversation) attachShell(dir, transcript, description string, run func(context.Context, string) (string, error)) {
	c.shellDescription, c.transcriptPath = description, transcript
	c.Tools = harness.Tools{"shell": func(ctx context.Context, script string) (string, error) {
		result, err := run(ctx, script)
		if err == nil {
			exit, _, _ := strings.Cut(result, "\n")
			if c.report != nil {
				if c.engine == nil {
					c.report(toolCompletion("shell", result))
				}
				if c.verbose || exit != "exit=0" {
					c.report(Update{Activity: display(exit)})
				}
			} else if !c.interactive || c.verbose || exit != "exit=0" {
				fmt.Fprintln(os.Stderr, display(exit))
			}
		}
		return result, err
	}}
	c.Boundaries.TranscriptDir = dir
	c.Signals = func() []string {
		info := "shell: " + description
		if c.Boundaries.AllowCompact {
			info += " Visible conversation and tool results are already included. " + transcript + " is an optional editable copy of completed exchanges, not the current request. You can remove or reorder items, drop results, or summarize in note. Edits load after the command."
		}
		return []string{info}
	}
}

func display(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, s)
}

func (c *conversation) chat(ctx context.Context, in io.Reader, out io.Writer) error {
	chat := &Chat{c: c, Model: c.modelID, Mode: "Chat only", ID: "ephemeral", Verbose: c.verbose, Runtime: "Classic"}
	chat.describeRunner()
	if task := c.launch.task; task != nil {
		tree, err := task.current()
		if err != nil {
			return err
		}
		chat.TaskLabel = tree.Node(task.id).Label()
	}
	if c.live {
		chat.Mode = "Live Bash"
	} else if chat.BoardOnly() {
		chat.Mode = "Board only"
	} else if c.Tools["shell"] != nil {
		chat.Mode = "Private Git copy"
	}
	if c.session != nil {
		chat.ID = c.session.id
	}
	if c.terminal != nil {
		return c.terminal(ctx, chat)
	}
	if c.prompt != "" {
		return c.turn(ctx, c.prompt, out)
	}
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 4<<20)
	if c.interactive {
		fmt.Fprintln(out, "/model ID · /models · /context · /context full · /context restore · Ctrl-C stop · /quit")
	}
	for {
		if c.interactive {
			fmt.Fprint(out, "› ")
			idle, stop := signal.NotifyContext(ctx, os.Interrupt)
			ready := make(chan bool, 1)
			go func() { ready <- lines.Scan() }()
			select {
			case ok := <-ready:
				stop()
				if !ok {
					return lines.Err()
				}
			case <-idle.Done():
				stop()
				return nil
			}
		} else if !lines.Scan() {
			return errors.Join(ctx.Err(), lines.Err())
		}
		prompt := lines.Text()
		if prompt == "/quit" || prompt == "/exit" {
			return nil
		}
		if prompt == "/models" || prompt == "/model" || strings.HasPrefix(prompt, "/model ") {
			id := strings.TrimSpace(strings.TrimPrefix(prompt, "/model"))
			if prompt == "/models" || id == "" {
				fmt.Fprintf(out, "Current: %s · /model ID to continue this chat\n", display(chat.Model))
				ids, err := chat.Models(ctx)
				if err != nil {
					fmt.Fprintln(out, err)
				} else {
					fmt.Fprintln(out, strings.Join(ids, "\n"))
				}
				continue
			}
			if !c.interactive {
				return errors.New("use --model ID for noninteractive chat")
			}
			question, err := chat.ModelChangePrompt(id)
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			fmt.Fprint(out, question, " [y/N] ")
			if !lines.Scan() {
				return lines.Err()
			}
			if strings.EqualFold(strings.TrimSpace(lines.Text()), "y") {
				if err := chat.ChangeModel(id, c.live); err != nil {
					fmt.Fprintln(out, err)
				} else {
					fmt.Fprintf(out, "Model: %s · Session %s\n", id, chat.ID)
				}
			}
			continue
		}
		if prompt == "/desk" || prompt == "/usage" || prompt == "/context" || strings.HasPrefix(prompt, "/context ") {
			text, err := (&Chat{c: c}).Inspect(prompt)
			if err != nil {
				return err
			}
			fmt.Fprint(out, text)
			continue
		}
		if strings.TrimSpace(prompt) == "" {
			continue
		}
		if err := c.turn(ctx, prompt, out); err != nil {
			return err
		}
	}
}

func (c *conversation) turn(ctx context.Context, prompt string, out io.Writer) error {
	if c.interactive {
		active, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		ctx = active
	}
	before := c.Harness.Transcript()
	answer, err := (&Chat{c: c}).Submit(ctx, prompt, nil)
	if err != nil {
		if !c.interactive || answer != "" {
			return err
		}
		if ctx.Err() != nil {
			fmt.Fprintln(out, "\nInterrupted · shell edits may remain")
		} else {
			fmt.Fprintln(out, "\nTurn failed:", display(err.Error()))
		}
		return nil
	}
	if c.streaming {
		fmt.Fprintln(out)
	} else {
		fmt.Fprintln(out, display(answer))
	}
	view := c.View()
	if after := c.Harness.Transcript(); after.Hidden != before.Hidden || after.Note != before.Note || (after.Edited == nil) != (before.Edited == nil) {
		fmt.Fprintf(os.Stderr, "[context edited · %d/%d exchanges visible · /context to inspect]\n", len(view.Context), len(c.Context))
	}
	if c.interactive {
		fmt.Fprintf(out, "[%s]\n", c.LastInput())
	}
	return nil
}

// Inspect or restore locally, without adding the command to the conversation.
func showContext(out io.Writer, h *harness.Harness, command string) {
	switch command {
	case "/context restore":
		h.Restore()
		fmt.Fprintln(out, "Restored all exchanges for the next turn.")
		return
	case "/context", "/context full":
	default:
		fmt.Fprintln(out, "/model ID · /models · /context · /context full · /context restore")
		return
	}
	view := h.View()
	fmt.Fprintf(out, "%s · %d/%d exchanges visible\n", h.LastInput(), len(view.Context), len(h.Context))
	if command == "/context full" {
		view = harness.View{Context: h.Context}
	}
	if view.Note != "" {
		fmt.Fprintln(out, display(view.Note))
	}
	for i, x := range view.Context {
		fmt.Fprintf(out, "%d. You: %s\n", i+1, display(x.Prompt))
		for _, result := range x.Results {
			if result.Call.Progress != "" {
				fmt.Fprintf(out, "   Model: %s\n", display(result.Call.Progress))
			}
			fmt.Fprintf(out, "   %s: %s\n   Result: %s\n", display(result.Call.Name), display(result.Call.Input), display(result.Output))
		}
		fmt.Fprintf(out, "   Model: %s\n", display(x.Answer))
	}
}
