package driver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"manager/agent"
	"manager/internal/shell"
)

// The CLI's own MCP timeouts in milliseconds, kept in this one place. A
// Manager tool call may run as long as its task, so the CLI must never end
// one first: the task's deadline and stop bound it. 2^31-1 is the longest
// a Node timer waits. MCP_TIMEOUT bounds the tool server's start.
var claudeTimeouts = []string{"MCP_TOOL_TIMEOUT=2147483647", "MCP_TIMEOUT=60000"}

// engineGrace is how long an engine's process group, the Claude CLI's or
// Docker Agent's, has after SIGTERM. Manager's tool server uses it to end
// a running shell or development command and release its workspace.
// SIGKILL ends what is left.
const engineGrace = 3 * time.Second

// --tools "" removes the CLI's built-in tools. Deny them by name again in
// case a release ignores that flag, which is when this list must be whole.
const claudeDenied = "Agent,Task,TaskCreate,TaskGet,TaskList,TaskUpdate,TaskOutput,TaskStop,Bash,BashOutput,KillShell,PowerShell,REPL,Monitor," +
	"Read,Write,Edit,MultiEdit,NotebookEdit,NotebookRead,Glob,Grep,LS,LSP,WebFetch,WebSearch,Skill,SlashCommand,TodoWrite,ToolSearch," +
	"ListMcpResourcesTool,ReadMcpResourceTool,CronCreate,CronDelete,CronList,EnterWorktree,ExitWorktree,EnterPlanMode,ExitPlanMode," +
	"AskUserQuestion,SendMessage,CrossSessionMessage,ListAgents"

// claudeShape is the CLI's own tool that --json-schema adds. It carries a
// requested shape and is no Manager tool call: never counted or streamed.
const claudeShape = "StructuredOutput"

// errLogin names a signed-out config_dir, so the operator knows to sign in.
var errLogin = errors.New("login_required")

// ClaudeCLI reports whether the approved private profile runs this Actor
// through the Claude CLI, on every account. It reveals no path or account
// detail.
func ClaudeCLI(home, name string, a agent.Actor) bool {
	c, err := load(home, name, a)
	if err != nil || c.Driver != "claude" {
		return false
	}
	for _, login := range c.logins {
		if login.Driver != "claude" {
			return false
		}
	}
	return true
}

// StayOnline says why the approved private profile runs each task in an
// engine process of its own and cannot keep an Agent online, or nil when it
// can. It reveals no path or account detail.
func StayOnline(home, name string, a agent.Actor) error {
	c, err := load(home, name, a)
	if err != nil {
		return nil
	}
	return c.online()
}

// online refuses an Agent kept online for a connection of several accounts,
// for a Claude CLI login and for a host shell, which only a foreground
// session may run. An Agent kept online serves only the Actor's
// own model on its account, and a task on another model runs in a process
// of its own.
func (c connection) online() error {
	switch {
	case c.HostShell:
		return errors.New("a host shell runs only in manager session ACTOR on the operator's own terminal and cannot keep an Agent online; talk to the Actor there")
	case len(c.logins) > 1:
		return errors.New("a connection of several accounts runs one process per task and cannot keep an Agent online")
	case c.Driver == "claude":
		return errors.New("the Claude CLI profile runs one process per task and cannot keep an Agent online")
	}
	return nil
}

// Online reports whether this task's profile may wake an Agent kept online.
func (t *Task) Online() bool { return t.profile.online() == nil }

// claude starts the profile's CLI with a fixed, short environment. The
// login comes only from config_dir. HOME and USER are the account's own,
// never the caller's: the CLI finds its macOS keychain entry by USER.
func (c connection) claude(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) || account.Username == "" {
		return nil, fail("driver_failed", "setup")
	}
	cmd := exec.CommandContext(ctx, c.Executable, args...)
	cmd.Dir = dir
	// A second after the group ends, Manager closes the CLI's pipes so a
	// child it left cannot hold the task.
	cmd.WaitDelay = time.Second
	// Stopping, a timeout or a line over the limit sends SIGTERM to the
	// CLI's whole group, including the manager __mcp server it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return shell.KillGroup(cmd.Process.Pid, syscall.SIGTERM) }
	cmd.Env = append([]string{
		"PATH=" + filepath.Dir(c.Executable) + ":/usr/bin:/bin", "HOME=" + account.HomeDir, "TMPDIR=" + dir,
		"CLAUDE_CONFIG_DIR=" + c.ConfigDir, "ENABLE_TOOL_SEARCH=false", "DISABLE_AUTOUPDATER=1", "USER=" + account.Username,
	}, claudeTimeouts...)
	return cmd, nil
}

// running holds the process group of each engine, a Claude CLI or Docker
// Agent, that a task of this Manager process runs, until the group has
// ended.
var running = struct {
	sync.Mutex
	groups map[int]bool
}{groups: make(map[int]bool)}

// tracked holds an engine's group in running until the returned function
// is called.
func tracked(pgid int) func() {
	running.Lock()
	defer running.Unlock()
	running.groups[pgid] = true
	return func() {
		running.Lock()
		defer running.Unlock()
		delete(running.groups, pgid)
	}
}

// tracked holds the engine's group in running until the returned function
// is called, and lists it in t.Groups for a task that answers another
// run's message, so that run's second Ctrl-C ends it too. A group that cannot be listed is
// killed at once, and the run fails before it can do anything.
func (t *Task) tracked(pgid int) func() {
	untrack := tracked(pgid)
	if t.Groups == "" {
		return untrack
	}
	unlist, err := shell.ListGroup(t.Groups, pgid)
	if err != nil {
		_ = shell.KillGroup(pgid, syscall.SIGKILL)
		return untrack
	}
	return func() {
		unlist()
		untrack()
	}
}

// KillGroups ends at once, with SIGKILL, the group of every engine a task
// of this process still runs, with what the engine started in it, as a
// stop does when the grace period is over. It is for a Manager that the
// operator ends before its turn has ended. It returns how many groups got
// the signal.
// Satisfies: S1.13.1.
func KillGroups() int {
	running.Lock()
	defer running.Unlock()
	killed := 0
	for pgid := range running.groups {
		if shell.KillGroup(pgid, syscall.SIGKILL) == nil {
			killed++
		}
	}
	return killed
}

// endGroup sends SIGTERM to a process group, then SIGKILL to whatever is
// left of it after the grace period. An empty group, or one KillGroup
// spares, returns at once.
func endGroup(pgid int, grace time.Duration) {
	if shell.KillGroup(pgid, syscall.SIGTERM) != nil {
		return
	}
	for end := time.Now().Add(grace); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(-pgid, 0) != nil {
			return
		}
	}
	_ = shell.KillGroup(pgid, syscall.SIGKILL)
}

// claudeLogin asks the CLI whether config_dir is signed in, without a model
// call. Only the loggedIn flag is read. The rest of the report names the
// account and never leaves this function.
func (c connection) claudeLogin(ctx context.Context, dir string) error {
	cmd, err := c.claude(ctx, dir, "auth", "status", "--json")
	if err != nil {
		return err
	}
	var out limitedOutput
	cmd.Stdout = &out
	ran := cmd.Run()
	var status struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if out.overflow || json.Unmarshal(out.buf.Bytes(), &status) != nil || status.LoggedIn == nil {
		return errCheck
	}
	if !*status.LoggedIn {
		return errLogin
	}
	return ran
}

func (t *Task) claudeModel() string {
	return strings.TrimPrefix(t.Model(), "anthropic/")
}

// claudeInstruction is the connection's run instruction, and asks a run
// with a schema to answer through the CLI's StructuredOutput tool at once,
// not first in text the CLI sends back.
func (c connection) claudeInstruction(schema json.RawMessage) string {
	text := c.runInstruction()
	if len(schema) == 0 {
		return text
	}
	return strings.Replace(text, "If request.schema is present return only matching JSON, without Markdown.",
		"Give the result only by calling "+claudeShape+" with an object matching request.schema, never as text.", 1)
}

// claudeArgs uses only Manager constants, the profile's model and the
// Process grants, and the request's schema for the CLI's structured
// output. Settings, slash commands, other MCP servers, Chrome and
// permission prompts stay off with or without tools. Session storage stays
// off too, except in a conversation of the operator's text session: its
// first turn stores the conversation under Manager's own id, and a later
// turn resumes it by that id alone, with every other argument as before.
// Satisfies: S1.9.2.
func (t *Task) claudeArgs(session string, schema json.RawMessage) ([]string, error) {
	servers := map[string]any{}
	if m := t.MCP; len(m.Tools) > 0 {
		servers["manager"] = map[string]any{"command": m.Executable, "args": m.Args}
	}
	config, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return nil, err
	}
	stored := []string{"--no-session-persistence", "--session-id", session}
	switch {
	case t.conv != nil && t.resume:
		stored = []string{"--resume", session}
	case t.conv != nil:
		stored = []string{"--session-id", session}
	}
	args := append([]string{"-p", "--model", t.claudeModel(), "--system-prompt", t.profile.claudeInstruction(schema),
		"--restricted", "--tools", "", "--disallowedTools", claudeDenied, "--disable-slash-commands", "--no-chrome",
		"--strict-mcp-config", "--mcp-config", string(config), "--setting-sources", ""}, stored...)
	args = append(args, "--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--output-format", "stream-json", "--verbose", "--include-hook-events")
	if len(schema) > 0 {
		args = append(args, "--json-schema", string(schema))
	}
	// No turn limit: a tool-free run has no tool to call, and with a schema
	// the CLI's own StructuredOutput retries end it, as
	// error_max_structured_output_retries. As with Docker Agent, the
	// Actor's timeout and a stop bound every run.
	if t.stream != nil && t.stream.preview {
		args = append(args, "--include-partial-messages")
	}
	if len(t.MCP.Tools) > 0 {
		args = append(args, "--allowedTools")
		for _, tool := range t.MCP.Tools {
			args = append(args, "mcp__manager__"+tool)
		}
	}
	return args, nil
}

// The CLI expands an @-mention in a prompt into a host file. JSON reads
// \u0040 as the same character, and @ occurs only inside JSON strings.
func claudeInput(body []byte) []byte {
	return bytes.ReplaceAll(body, []byte("@"), []byte(`\u0040`))
}

func (t *Task) runClaude(ctx context.Context, lease *os.File, body []byte, schema *jsonschema.Resolved) (answer json.RawMessage, err error) {
	// A conversation's runs share its id and working folder; any other run
	// has its own.
	parent, c := ctx, t.conv
	defer func() { t.settle(parent.Err() != nil, err) }()
	dir := ""
	if c != nil {
		dir, t.BackendID = c.dir, c.id
	} else {
		if dir, err = os.MkdirTemp("", "manager-task-"); err != nil {
			return nil, errors.New("workspace_failed")
		}
		defer os.RemoveAll(dir)
		t.BackendID = newSessionID()
	}
	// The CLI gets the schema as the envelope carries it to the model.
	var envelope struct {
		Request struct{ Schema json.RawMessage }
	}
	if json.Unmarshal(body, &envelope) != nil || (schema != nil) != (envelope.Request.Schema != nil) {
		return nil, errors.New("invalid_input")
	}
	args, err := t.claudeArgs(t.BackendID, envelope.Request.Schema)
	if err != nil {
		return nil, errors.New("invalid_input")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd, err := t.login().claude(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	// A conversation goes into the Actor's own project folder, so one
	// Actor's session can never continue another's, and the CLI's
	// automatic compaction stays on: the conversation goes on past one
	// context. A fresh run of an Actor that starts on its notes keeps its
	// own context, so compaction is off for it alone.
	if c != nil {
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_PROJECT_DIR_NAME="+c.folder)
	} else if t.onNotes() {
		cmd.Env = append(cmd.Env, "DISABLE_AUTO_COMPACT=1")
	}
	body = claudeInput(body)
	t.Usage.frame(len(t.profile.claudeInstruction(envelope.Request.Schema)) + len(body))
	events := &claudeEvents{task: t, stop: stop, pending: make(map[string]string), calls: make(map[string]bool), shaped: schema != nil,
		conversation: c != nil, resume: t.resume}
	cmd.Stdin, cmd.Stdout, cmd.ExtraFiles = bytes.NewReader(body), events, []*os.File{lease}
	stderr := captureStderr(cmd)
	// Its words are read once the run's group has ended, below.
	defer func() { t.words.stderr = stderr(err != nil) }()
	if err = cmd.Start(); err == nil {
		defer t.tracked(cmd.Process.Pid)()
		err = cmd.Wait()
	}
	// What the CLI left running, its tool server included, gets the grace
	// period to finish, so no command outlives the task.
	if cmd.Process != nil {
		endGroup(cmd.Process.Pid, engineGrace)
	}
	// Without the CLI's final total the running sum lacks most output
	// tokens and any cost, so it stays marked partial.
	if !events.done && t.Usage != nil && t.Usage.ModelCalls > 0 {
		t.Usage.Partial = true
	}
	// A CLI that cannot resume the conversation, such as one that no
	// longer has it, exits by itself before its first event. A stop or a
	// timeout that ends it first answers as it does for any run, and keeps
	// the conversation.
	if t.resume && !events.started && events.failure == nil && parent.Err() == nil {
		return nil, fail("driver_failed", "conversation_lost")
	}
	if err != nil && events.failure == nil {
		// A stream that began ends without its result when the CLI exits.
		if events.started && !events.done {
			return nil, fail("driver_failed", "no_result")
		}
		return nil, fail("driver_failed", "exit")
	}
	return events.result(schema)
}

// claudeEvents checks the CLI's stream-json transcript line by line. The
// first event describes this run as requested, no hook runs, every event
// belongs to this run's session, every tool is a granted Manager tool,
// every result answers a pending call and one final result closes the run.
// A violation or a line over the size limit stops the CLI at once. The
// run's total output is bounded only by its deadline, as the verbose stream
// repeats each tool result. Only tool names, text deltas and numeric usage
// leave this reader.
// Satisfies: S1.9.2.
type claudeEvents struct {
	task    *Task
	stop    func()
	buffer  bytes.Buffer
	pending map[string]string
	calls   map[string]bool
	answer  string
	started bool
	done    bool
	failure error
	// shaped marks a run with a schema: its answer is the CLI's structured
	// output, never the model's text.
	shaped bool
	// conversation marks a run of a conversation the CLI stores, and
	// resume one that continues it.
	conversation, resume bool
}

func (w *claudeEvents) Write(p []byte) (int, error) {
	if w.failure == nil {
		w.buffer.Write(p)
	}
	for w.failure == nil {
		i := bytes.IndexByte(w.buffer.Bytes(), '\n')
		if i > maxOutput || i < 0 && w.buffer.Len() > maxOutput {
			w.failure = fail("response_too_large", "too_large")
		} else if i < 0 {
			break
		} else {
			w.consume(w.buffer.Next(i + 1))
		}
	}
	if w.failure != nil {
		w.stop()
		return 0, w.failure
	}
	return len(p), nil
}

func (w *claudeEvents) tool(name string) (string, bool) {
	tool, ok := strings.CutPrefix(name, "mcp__manager__")
	return tool, ok && slices.Contains(w.task.MCP.Tools, tool)
}

type claudeEvent struct {
	Type, Subtype  string
	Session        string `json:"session_id"`
	CallID         string `json:"tool_use_id"`
	Parent         string `json:"parent_tool_use_id"`
	ToolName       string `json:"tool_name"`
	Tools          []string
	MCPServers     []struct{ Name, Status string } `json:"mcp_servers"`
	PermissionMode string                          `json:"permissionMode"`
	Model          string
	Plugins        []struct{ Source string }
	Skills         []json.RawMessage
	SlashCommands  []json.RawMessage `json:"slash_commands"`
	OutputStyle    *string           `json:"output_style"`
	HookID         string            `json:"hook_id"`
	HookEvent      string            `json:"hook_event"`
	Error          string
	Failed         bool `json:"is_error"`
	Result         string
	Errors         json.RawMessage
	Structured     json.RawMessage `json:"structured_output"`
	Usage          json.RawMessage
	Cost           float64 `json:"total_cost_usd"`
	Event          struct{ Delta struct{ Type, Text string } }
	Message        struct {
		ID      string
		Usage   json.RawMessage
		Content []struct {
			Type, ID, Name string
			CallID         string `json:"tool_use_id"`
			Failed         bool   `json:"is_error"`
		}
	}
}

// checkInit compares the CLI's own account of the run with the request.
// Each field has its own code, so a live run names the one that differs.
func (w *claudeEvents) checkInit(e claudeEvent) error {
	t := w.task
	if e.Session != t.BackendID {
		return errors.New("init_session")
	}
	if e.Tools == nil {
		return errors.New("init_tools")
	}
	for _, name := range e.Tools {
		if _, ok := w.tool(name); !ok && (!w.shaped || name != claudeShape) {
			return errors.New("init_tools")
		}
	}
	if e.MCPServers == nil {
		return errors.New("init_mcp_servers")
	}
	for _, server := range e.MCPServers {
		if server.Name != "manager" || len(t.MCP.Tools) == 0 {
			return errors.New("init_mcp_servers")
		}
	}
	if e.PermissionMode != "dontAsk" {
		return errors.New("init_permission_mode")
	}
	if e.Model != t.claudeModel() {
		return errors.New("init_model")
	}
	// Only the CLI's built-in plugins may load, and nothing that adds
	// instructions or commands. An absent field passes. Paths are not read.
	for _, plugin := range e.Plugins {
		if !strings.HasSuffix(plugin.Source, "@builtin") {
			return errors.New("init_plugins")
		}
	}
	if len(e.Skills) != 0 {
		return errors.New("init_skills")
	}
	if len(e.SlashCommands) != 0 {
		return errors.New("init_slash_commands")
	}
	if e.OutputStyle != nil && *e.OutputStyle != "default" {
		return errors.New("init_output_style")
	}
	// Without its granted tools the model would only say it has none.
	for _, tool := range t.MCP.Tools {
		if !slices.Contains(e.Tools, "mcp__manager__"+tool) {
			return errors.New("init_tools_missing")
		}
	}
	if w.shaped && !slices.Contains(e.Tools, claudeShape) {
		return errors.New("init_tools_missing")
	}
	if len(t.MCP.Tools) > 0 && !slices.ContainsFunc(e.MCPServers, func(s struct{ Name, Status string }) bool {
		return s.Name == "manager" && s.Status == "connected"
	}) {
		return errors.New("init_mcp_disconnected")
	}
	return nil
}

func (w *claudeEvents) consume(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e claudeEvent
	t := w.task
	invalid := func(reason string) { w.failure = fail("invalid_response", reason) }
	if w.done {
		invalid("out_of_order")
		return
	}
	if json.Unmarshal(line, &e) != nil {
		invalid("unreadable")
		return
	}
	// Managed settings still load hooks, which would see the prompt.
	if strings.HasPrefix(e.Subtype, "hook_") || e.HookID != "" || e.HookEvent != "" || strings.HasPrefix(e.CallID, "hook-") {
		w.failure = errors.New("hook_event")
		return
	}
	if !w.started {
		w.started = true
		switch {
		case e.Type != "system" || e.Subtype != "init":
			w.failure = fail("init_missing", "out_of_order")
		case w.conversation && e.Session != t.BackendID:
			w.other()
		default:
			w.failure = w.checkInit(e)
		}
		return
	}
	if e.Session != "" && e.Session != t.BackendID {
		w.other()
		return
	}
	switch e.Type {
	case "system":
		if e.Subtype == "init" {
			w.failure = w.checkInit(e)
		}
	case "rate_limit_event", "auth_status", "tool_use_summary":
	case "tool_progress":
		// A call running 30 seconds or more gets a heartbeat every 30
		// seconds, under its own id, naming the call as parent and its tool.
		tool, ok := w.tool(e.ToolName)
		if e.ToolName != "" && !ok && (!w.shaped || e.ToolName != claudeShape) {
			w.failure = fail("unexpected_tool", "not_granted")
		} else if call := cmp.Or(e.Parent, e.CallID); w.pending[call] == "" || e.ToolName != "" && w.pending[call] != tool {
			invalid("out_of_order")
		}
	case "stream_event":
		if text := e.Event.Delta.Text; e.Event.Delta.Type == "text_delta" && text != "" && t.stream != nil && t.stream.preview {
			t.stream.Emit("delta", text)
		}
	case "assistant", "user":
		if e.Type == "assistant" && e.Error == "authentication_failed" {
			w.failure = errLogin
			return
		}
		// The CLI repeats a model call's message once per content block.
		if id := e.Message.ID; e.Type == "assistant" && id != "" && !w.calls[id] {
			w.calls[id] = true
			if t.Usage.report(claudeReading(e.Message.Usage, 0, true)) && t.Meter != nil {
				t.Meter.Usage(t.Usage.meter())
			}
		}
		for _, block := range e.Message.Content {
			switch block.Type {
			case "tool_use":
				tool, ok := w.tool(block.Name)
				shape := w.shaped && block.Name == claudeShape
				if e.Type != "assistant" || !ok && !shape {
					w.failure = fail("unexpected_tool", "not_granted")
					return
				}
				if block.ID == "" {
					invalid("unreadable")
					return
				}
				if w.pending[block.ID] != "" {
					invalid("out_of_order")
					return
				}
				if w.pending[block.ID] = tool; shape {
					continue
				}
				t.Usage.call(tool)
				if t.stream != nil {
					t.stream.Emit("tool", "manager."+tool)
				}
			case "tool_result":
				tool := w.pending[block.CallID]
				if e.Type != "user" || tool == "" {
					invalid("out_of_order")
					return
				}
				delete(w.pending, block.CallID)
				// The CLI refuses a mismatching shape and the model tries again.
				if block.Failed && tool != claudeShape {
					w.failure = toolFailed(tool, callID(block.CallID))
					return
				}
			case "text", "thinking", "redacted_thinking":
			default:
				w.failure = fail("unexpected_tool", "not_granted")
				return
			}
		}
	case "result":
		if e.Session != t.BackendID {
			w.other()
			return
		}
		if len(w.pending) != 0 {
			invalid("unfinished")
			return
		}
		w.done = true
		// The run's total replaces the running sum of its model calls. A
		// resumed run may report the conversation's total instead: it is
		// this run's own only when its input is the sum of this run's
		// calls, and otherwise those calls' sums stay.
		if len(e.Usage) != 0 {
			var total Usage
			total.report(claudeReading(e.Usage, e.Cost, false))
			if !w.resume || w.ownTotals(total.Tokens) {
				t.Usage.Tokens, t.Usage.InvalidCounters = total.Tokens, total.InvalidCounters
			}
			if total.CostUSD != nil {
				t.Usage.CostUSD = w.ownCost(*total.CostUSD)
			}
		}
		// Past the CLI's own retries a shaped run has no answer, and fails
		// as a mismatch would.
		retried := w.shaped && e.Subtype == "error_max_structured_output_retries"
		if (e.Failed || e.Subtype != "success") && !retried {
			w.failure = fail("driver_failed", "engine_error")
			// The CLI's own account of the error goes only to the
			// operator's private file.
			t.words.keep(e.Subtype, e.Result, string(e.Errors))
			// A signed-out CLI reports success with an error and only this
			// fixed text. The text itself never reaches the result.
			if e.Failed && strings.HasPrefix(e.Result, "Not logged in") {
				w.failure = errLogin
			}
			// A conversation past the model's context fails with this
			// fixed text, and no later turn of it could succeed.
			if w.conversation && strings.HasPrefix(e.Result, "Prompt is too long") {
				w.failure = fail("driver_failed", "conversation_too_long")
			}
		}
		w.answer = e.Result
		if w.shaped {
			w.answer = ""
			if !retried {
				w.answer = string(e.Structured)
			}
		}
	default:
		invalid("unknown_event")
	}
}

// other fails a run on an event of another session. In a conversation it
// means the CLI did not continue Manager's own, which is lost.
func (w *claudeEvents) other() {
	if w.conversation {
		w.failure = fail("driver_failed", "conversation_lost")
	} else {
		w.failure = fail("invalid_response", "other_session")
	}
}

// ownTotals reports whether a resumed run's reported totals are its own:
// their input, cache reads and writes included, is the sum of this run's
// model calls.
func (w *claudeEvents) ownTotals(total *Tokens) bool {
	calls := w.task.Usage.Tokens
	return total != nil && calls != nil && !w.task.Usage.InvalidCounters && total.Input == calls.Input
}

// ownCost is a run's own share of the total cost the CLI reports. A fresh
// run's total is its own. A conversation's run takes the total less the
// last total the CLI reported, never below zero: a smaller total is this
// run's alone, as a CLI that restored no earlier cost reports it.
// Satisfies: F1.14, S1.9.2.
func (w *claudeEvents) ownCost(total float64) *float64 {
	c := w.task.conv
	if c == nil {
		return &total
	}
	own := total
	if total >= c.cost {
		own = total - c.cost
	}
	c.cost = total
	return &own
}

func (w *claudeEvents) result(schema *jsonschema.Resolved) (json.RawMessage, error) {
	if w.failure == nil && w.buffer.Len() != 0 {
		w.consume(w.buffer.Bytes())
	}
	if w.failure != nil {
		return nil, w.failure
	}
	if !w.started {
		return nil, fail("init_missing", "empty")
	}
	// Manager checks a shaped run's object itself; absent, it is no result.
	switch {
	case !w.done:
		return nil, fail("invalid_response", "cut_off")
	case !w.shaped && strings.TrimSpace(w.answer) == "":
		return nil, fail("invalid_response", "no_answer")
	case w.shaped && len(w.answer) == 0:
		return nil, fail("invalid_result", "absent")
	}
	return checkedResult(w.answer, schema)
}

// claudeReading maps Claude's usage to Docker Agent's per-call reading so
// both engines share one set of counter checks. Cache reads and writes are
// apart from fresh input. A call's whole prompt is its measured context.
// The CLI reports no context limit, so it stays unknown.
func claudeReading(raw json.RawMessage, cost float64, call bool) json.RawMessage {
	var v struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
		Read   *int64 `json:"cache_read_input_tokens"`
		Write  *int64 `json:"cache_creation_input_tokens"`
	}
	_ = json.Unmarshal(raw, &v)
	reading := map[string]any{"cost": cost, "last_message": map[string]*int64{
		"input_tokens": v.Input, "output_tokens": v.Output, "cached_input_tokens": v.Read, "cached_write_tokens": v.Write,
	}}
	if call && v.Input != nil && v.Read != nil && v.Write != nil {
		reading["context_length"] = *v.Input + *v.Read + *v.Write
	}
	data, _ := json.Marshal(reading)
	return data
}
