package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/services"
	"manager/internal/volume"
)

// A request ID is the application's key for a retry; 128 characters hold
// a UUID or any composite key.
var requestID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var workspacePattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// ValidRequestID reports whether the task protocol accepts this identifier.
func ValidRequestID(id string) bool { return requestID.MatchString(id) }

// Only absence selects the shared workspace. Explicit null, an empty
// string or a duplicate key must never silently select another instance.
type workspaceID string

func (id *workspaceID) UnmarshalJSON(data []byte) error {
	var value string
	if *id != "" || json.Unmarshal(data, &value) != nil || !workspacePattern.MatchString(value) {
		return errors.New("invalid workspace_id")
	}
	*id = workspaceID(value)
	return nil
}

// Only an omitted model uses the Actor's own model implicitly. The Actor's
// private connection decides which well-formed model has an account.
type modelName string

func (m *modelName) UnmarshalJSON(data []byte) error {
	var value string
	if *m != "" || json.Unmarshal(data, &value) != nil || !agent.ValidModel(value) {
		return errors.New("invalid model")
	}
	*m = modelName(value)
	return nil
}

// Only an omitted account lets the operator's order choose. The private
// connection decides which well-formed names it approves.
type accountName string

func (n *accountName) UnmarshalJSON(data []byte) error {
	var value string
	if *n != "" || json.Unmarshal(data, &value) != nil || !driver.ValidName(value) {
		return errors.New("invalid account")
	}
	*n = accountName(value)
	return nil
}

// Only "none" is a word for checks: it asks a review for its candidate
// without the project's gate. Absence runs the gate where the operator
// granted one.
type checksWord string

func (w *checksWord) UnmarshalJSON(data []byte) error {
	var value string
	if *w != "" || json.Unmarshal(data, &value) != nil || value != "none" {
		return errors.New("invalid checks")
	}
	*w = checksWord(value)
	return nil
}

// TaskResponse is returned to the calling application. Only identifiers,
// status and safe failure codes are retained after completion.
// Satisfies: F1.7.
type TaskResponse struct {
	Account    string          `json:"account,omitempty"`
	Model      string          `json:"model,omitempty"`
	Candidate  string          `json:"candidate,omitempty"`
	Checks     string          `json:"checks,omitempty"`
	Gate       *services.Gate  `json:"gate,omitempty"`
	ChangeID   string          `json:"change_id,omitempty"`
	InstanceID string          `json:"instance_id,omitempty"`
	RequestID  string          `json:"request_id,omitempty"`
	ProcessID  string          `json:"process_id,omitempty"`
	BackendID  string          `json:"backend_id,omitempty"`
	Status     string          `json:"status"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	Cause      *driver.Cause   `json:"cause,omitempty"`
	// Copy is present only when the task's first shell command kept its
	// regular development copy behind the granted branch.
	Copy *services.Copy `json:"copy,omitempty"`
}

func (res *TaskResponse) bind(p Process) {
	res.Account, res.Model, res.Copy = p.Account, p.Model, p.Copy
	res.InstanceID = p.InstanceID
	res.ProcessID, res.BackendID, res.Status = p.ID, p.BackendID, p.Status
}

type taskRequest struct {
	Model          modelName   `json:"model,omitempty"`
	Account        accountName `json:"account,omitempty"`
	VerifyChanges  bool        `json:"verify_changes,omitempty"`
	Checks         checksWord  `json:"checks,omitempty"`
	Previous       string      `json:"previous_change,omitempty"`
	AllowSplit     bool        `json:"allow_split,omitempty"`
	CaptureChanges bool        `json:"capture_changes,omitempty"`
	Review         *review     `json:"-"`
	Project        string      `json:"project,omitempty"`
	WorkspaceID    workspaceID `json:"workspace_id,omitempty"`
	Scope          workScope   `json:"scope,omitempty"`
	branch         *branch
	session        *Session
	started        func(string)
	expected       *uint64
	apiBinding     *string
	// copy addresses a reply of a teammate with a shell: its own instance.
	copy      *replyCopy
	Version   int             `json:"version"`
	RequestID string          `json:"request_id"`
	Input     json.RawMessage `json:"input"`
}

// UniqueFields checks the original envelope before Go or the MCP SDK can
// collapse duplicate project, workspace or message selectors.
func UniqueFields(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		name = strings.ToLower(name)
		if err != nil || !ok || seen[name] || d.Decode(new(json.RawMessage)) != nil {
			return false
		}
		seen[name] = true
	}
	last, err := d.Token()
	return err == nil && last == json.Delim('}') && d.Decode(new(any)) == io.EOF
}

func readTask(src io.Reader) (taskRequest, bool) {
	const limit = services.RequestLimit
	data, err := io.ReadAll(io.LimitReader(src, limit+1))
	var q taskRequest
	if err != nil || len(data) > limit || !utf8.Valid(data) || !UniqueFields(data) {
		return q, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var envelope struct {
		*taskRequest
		Review json.RawMessage `json:"review"`
	}
	envelope.taskRequest = &q
	// checks belongs only to a request that asks for a candidate.
	if d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || q.Version != 1 || !requestID.MatchString(q.RequestID) ||
		q.Project != "" && !volume.ValidName(q.Project) || len(q.Input) == 0 || q.Input[0] != '{' || q.Checks != "" && !q.VerifyChanges {
		return q, false
	}
	if envelope.Review != nil {
		d = json.NewDecoder(bytes.NewReader(envelope.Review))
		d.DisallowUnknownFields()
		if d.Decode(&q.Review) != nil || q.Review == nil {
			return q, false
		}
	}
	return q, true
}

// CheckConnection checks the host binding of a registered Actor without
// creating a Process or sending a task to the model.
func (h *Host) CheckConnection(ctx context.Context, name string) error {
	r, err := Read(h.home)
	if err != nil {
		return errors.New("registry_unavailable")
	}
	a, ok := r.Actors[name]
	if !ok {
		return errors.New("unknown_actor")
	}
	return driver.Check(ctx, h.home, name, a)
}

// An instance is a logical address within the current registry. Keep the
// workspace key out of history and the provider input. The hashed label
// keeps the word runner, as every instance ID stored so far was made
// with it.
func (q taskRequest) instanceID(name string, a agent.Actor) string {
	// A reply's instance follows its sender, project and thread, never a
	// workspace ID a request chose.
	if q.copy != nil {
		return q.copy.instance
	}
	if (!a.Instances && a.Agent.Driver != "harness") || q.WorkspaceID == "" {
		return ""
	}
	data, _ := json.Marshal([]string{"manager-runner-v1", name, a.Identity, a.Role, q.Project, string(q.WorkspaceID)})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (res *TaskResponse) admit(r *Registry, name, instance string) (int, bool) {
	for _, p := range r.Processes {
		if p.RequestID != res.RequestID {
			continue
		}
		if p.Actor != name || p.InstanceID != instance {
			res.Error = "request_conflict"
		} else {
			res.bind(p)
			res.Error = "duplicate_request"
		}
		return 0, false
	}
	if _, ok := r.Actors[name]; !ok {
		res.Error = "unknown_actor"
		return 0, false
	}
	if instance != "" {
		for _, p := range r.Processes {
			if p.active() && p.InstanceID == instance {
				res.Error = "instance_busy"
				return 0, false
			}
		}
	}
	slot, available := r.nextSlot(name)
	if !available {
		res.Error = "actor_busy"
	} else {
		res.Error = r.limit(name, time.Now())
	}
	return slot, res.Error == ""
}

// RunTask accepts one versioned request. The driver preflight and execution
// both run outside the registry lock. Recheck the revision and the request
// under the lock before granting a lease to exactly one caller.
// Satisfies: F1.7, F1.8.
func (h *Host) RunTask(ctx context.Context, name string, src io.Reader) TaskResponse {
	return h.RunTaskObserved(ctx, name, src, nil, nil)
}

// RunTaskObserved optionally pins a registration revision and reports the
// committed Process ID before dispatch. Refusals have no callback.
func (h *Host) RunTaskObserved(ctx context.Context, name string, src io.Reader, expected *uint64, started func(string)) TaskResponse {
	return h.submit(ctx, name, src, expected, nil, started)
}

// RunAPITask also pins inbox access to the profile available at handshake.
// A stale application connection must not consume a new binding's updates.
func (h *Host) RunAPITask(ctx context.Context, name string, src io.Reader, revision uint64, box *Inbox, started func(string)) TaskResponse {
	var binding string
	if box != nil && box.host == h && box.name == name && box.revision == revision {
		binding = box.binding
	}
	return h.submit(ctx, name, src, &revision, &binding, started)
}

func (h *Host) submit(ctx context.Context, name string, src io.Reader, expected *uint64, binding *string, started func(string)) TaskResponse {
	q, valid := readTask(src)
	if !valid {
		return TaskResponse{Status: "refused", Error: "invalid_request"}
	}
	q.started, q.expected, q.apiBinding = started, expected, binding
	return h.runTask(ctx, name, q, nil)
}

func (h *Host) runTask(ctx context.Context, name string, q taskRequest, from *messenger) TaskResponse {
	res := TaskResponse{RequestID: q.RequestID, Status: "refused"}
	before, err := h.Snapshot()
	if err != nil {
		res.Error = "registry_unavailable"
		return res
	}
	if q.expected != nil && *q.expected != before.Revision {
		res.Error = "revision_changed"
		return res
	}
	host := driver.HostShell(h.home, name, before.Actors[name])
	if host {
		if err := q.hostShell(before.Actors[name], from); err != nil {
			res.refuse(err)
			return res
		}
	}
	instance := q.instanceID(name, before.Actors[name])
	if before.Actors[name].Instances && instance == "" {
		res.Error = "workspace_required"
		return res
	}
	if _, ok := res.admit(&before, name, instance); !ok {
		return res
	}
	if from != nil && !from.allowed(&before, name) {
		res.Error = "message_denied"
		return res
	}
	a := before.Actors[name]
	transfer, err := h.authorizeHandoff(ctx, before, name, q, from)
	if err != nil {
		res.refuse(err)
		return res
	}
	if q.Scope != "" && (from != nil || q.Review != nil || q.Project == "" || q.WorkspaceID == "" || !h.OpenInbox(&before, name).SupportsBoard()) {
		res.Error = "board_unavailable"
		return res
	}
	var stream *driver.Stream
	if q.session != nil {
		if !a.Agent.ModelTask() || before.Revision != q.session.revision {
			res.Error = "session_changed"
			return res
		}
		stream = &q.session.stream
		// A development copy's run record replaces the replay of earlier
		// turns. Decide it as admission wires the record, which refuses the
		// turn if the two disagree.
		probe := before.newProcess(name)
		probe.Project, probe.WorkspaceScope, probe.Handoff = q.Project, q.WorkspaceID.scope(), transfer
		if host {
			probe.Operator = q.session.operator
		}
		// A native client's shell carries its terminal key before the task
		// that confirms it exists; admission checks the real one.
		if bound, ok := driver.Shell(h.home, name, q.Project, q.WorkspaceID.scope(), a); ok {
			probe.TerminalBinding = bound.TerminalKey
		}
		config, ok := probe.shellTool(h.home, before.modelTools(&probe))
		stream.Recorded = ok && config.Recorded()
	}
	task, err := driver.Prepare(ctx, h.home, name, a, before.Roles[a.Role].Brief, q.Input, stream, before.Timeout(name), string(q.Model), string(q.Account))
	if err != nil {
		res.refuse(err)
		return res
	}
	shellGranted := from == nil && slices.Contains(before.AccessFor(name).MCP["manager"], "shell")
	terminal, ok := task.TerminalBinding(q.Project, q.WorkspaceID.scope(), shellGranted)
	if !ok {
		res.Error = "terminal_unavailable"
		return res
	}
	if err := task.Ready(ctx); err != nil {
		res.refuse(err)
		return res
	}
	var lease *os.File
	err = h.locked(func(r *Registry) error {
		slot, ok := res.admit(r, name, instance)
		if !ok {
			return nil
		}
		if ctx.Err() != nil {
			res.Error = "interrupted"
			return nil
		}
		if r.Revision != before.Revision {
			res.Error = "revision_changed"
			return nil
		}
		if from != nil && !from.allowed(r, name) {
			res.Error = "message_denied"
			return nil
		}
		if a.Agent.ModelTask() {
			if !driver.AccountPermitted(h.home, name, a, task.Account, task.Model(), task.AccountBinding) {
				res.refuse(driver.Fail("model_unavailable", "no_account"))
				return nil
			}
			// A reply in a copy runs its own engine process, in a group its
			// sender's second Ctrl-C can find, never an Agent kept online.
			if q.copy == nil {
				if err := h.attachAgent(r, name, task); err != nil {
					res.refuse(err)
					return nil
				}
			}
		}
		p := r.newProcess(name)
		p.TerminalBinding = terminal
		p.Account, p.Model, p.AccountBinding = task.Account, task.Model(), task.AccountBinding
		task.ProcessID, p.RequestID = p.ID, q.RequestID
		if q.branch != nil {
			current, ok := q.branch.authorize(r, name, q)
			if !ok || *current != *transfer {
				res.Error = "handoff_unavailable"
				return nil
			}
			p.ParentID = transfer.Source
		}
		p.Handoff = transfer
		p.InstanceID = instance
		p.Stoppable = a.Agent.ModelTask()
		p.Project = q.Project
		// Volume grants continue to use Project alone.
		p.WorkspaceScope = q.WorkspaceID.scope()
		p.Slot = slot
		var err error
		lease, err = h.lease(p.leaseName())
		if err != nil {
			return err
		}
		if lease == nil {
			res.Error = "actor_busy"
			return nil
		}
		if q.session != nil {
			p.SessionID = q.session.id
		}
		if host {
			p.Operator = q.session.operator
		}
		// A reply names its sender before its tools are chosen. A teammate
		// with a shell answers with its own tools but no send, request,
		// inbox or board; any other answers with none. Its engine and
		// commands are listed where the sender's second Ctrl-C ends them,
		// when the sender's tool server lists itself there.
		if from != nil {
			p.From, p.ParentID = from.name, from.id
			if from.listed {
				task.Groups = from.groups
			}
			if q.copy == nil {
				p.Access = agent.Access{}
			} else {
				p.Thread = q.copy.thread
			}
		}
		var tools []string
		if (from == nil || q.copy != nil) && a.Agent.ModelTask() {
			tools = r.modelTools(&p)
		}
		// The model starts on the notes in the workspace its shell uses.
		if config, ok := p.shellTool(h.home, tools); ok {
			task.Workspace = config
			task.Record = config.Record(p.ID, p.Started)
		}
		// A session turn decided before admission whether a run record
		// replaces its replay. Refuse it when the record here disagrees, so
		// no turn runs with neither.
		if stream != nil && stream.Recorded != task.Record.Kept() {
			res.Error = "session_connection_changed"
			return nil
		}
		if from != nil && from.permission != "" {
			from.recordSend(r)
		}
		if len(tools) > 0 {
			if slices.Contains(tools, "inbox") && h.claimInbox(r, &p, task, q.apiBinding) != nil {
				res.Error = "inbox_unavailable"
				return nil
			}
			task.MCP = driver.MCP{Executable: h.executable, Args: []string{"__mcp", h.home, name, p.ID}, Tools: tools}
		}
		p.Connection, p.Usage = task.Connection, task.Usage
		p.BackendID, p.Status = task.BackendID, "running"
		if q.Scope != "" {
			if err := h.startBoard(r, &p, string(q.Scope)); err != nil {
				res.Error = err.Error()
				return nil
			}
		}
		r.Processes = append(r.Processes, p)
		if err := h.save(r); err != nil {
			return err
		}
		res.bind(p)
		return nil
	})
	if lease != nil {
		defer lease.Close()
	}
	if err != nil {
		res.Error = "registry_unavailable"
		return res
	}
	if res.Error != "" {
		return res
	}
	// Until the run ends, a second Ctrl-C finds what its tool server lists.
	defer h.holdRun(res.ProcessID)()
	// The task's own process writes the record's opening, request, answer
	// and end entries; its tool server writes the shell calls.
	task.Record.Start(task.Account, task.Model())
	if a.Agent.ModelTask() {
		var release, stopMeter func()
		ctx, release = h.watchStop(ctx, res.ProcessID)
		defer release()
		// A reading after the final write finds no running Process.
		task.Meter, stopMeter = h.meter(name, res.ProcessID)
		defer stopMeter()
	}
	if q.started != nil {
		q.started(res.ProcessID)
	}
	shown := func() {}
	if stream != nil {
		stream.Emit("started", res.ProcessID)
		if task.Record.Kept() {
			// Each shell call of this run shows as its command, so a
			// themed session leaves out the shell's tool name.
			stream.Emit("record", "")
			shown = follow(task.Record, stream.Emit)
		}
	}
	// One deadline for the task: a review's gate and staging and the
	// engine's turn all come out of it, on either route.
	timed, cancel := task.Start(ctx)
	defer cancel()
	result, runErr := taskWithHandoff(timed, h, name, task.Groups, q, &res, func() (json.RawMessage, error) {
		return task.Run(timed, lease)
	})
	shown()
	err = h.locked(func(r *Registry) error {
		p := r.live(name, res.ProcessID)
		if p == nil {
			return errors.New("lost reservation")
		}
		p.BackendID, p.Connection = task.BackendID, task.Connection
		if runErr == nil && q.Review != nil && q.source(*r, name) == nil {
			runErr, result, res.ChangeID = handoffFailed("changed"), nil, ""
		}
		// A send's review whose gate failed, and a review whose gate used
		// the deadline up, keep what the gate did.
		gated := errors.Is(runErr, errGateFailed) || errors.Is(runErr, errGateTimeout)
		if runErr != nil {
			res.Candidate = ""
			if !gated {
				res.Checks, res.Gate = "", nil
			}
		}
		mergeObservations(task.Usage, p.Usage)
		p.Usage = task.Usage
		var box mailbox
		if p.InboxBinding != "" {
			box = p.mailbox()
		}
		if runErr != nil && errors.Is(context.Cause(ctx), errStopped) && runErr.Error() == "interrupted" {
			p.Failure = "interrupted"
			// Only the stop its sender's end made lets a reply count the
			// usage measured until then (Process.cut).
			p.EndedBySender = p.EndedBySender || context.Cause(ctx) == errSenderEnded
			p.finish("stopped")
		} else if runErr != nil {
			p.Failure, p.Cause = runErr.Error(), p.cause(runErr)
			if gated && p.Handoff != nil {
				p.Handoff.Checks, p.Handoff.Gate = res.Checks, res.Gate
			}
			p.finish("failed")
		} else {
			if p.Handoff != nil {
				// Only a recorded candidate can be handed over later.
				p.Handoff.ChangeID, p.Handoff.Candidate, p.Handoff.Checks = res.ChangeID, res.Candidate, res.Checks
				p.Handoff.Gate = res.Gate
			}
			p.finish("succeeded")
		}
		if err := h.save(r); err != nil {
			return err
		}
		if box.file != "" {
			// A failed cleanup is retried on the next access using the
			// committed status. Never rerun a successful provider call.
			if q.Scope != "" {
				_, _ = h.loadBoard(r, box.board)
			}
			_ = h.withQueue(r, box, nil)
		}
		res.bind(*p)
		res.Error, res.Cause, res.Result = p.Failure, p.Cause, result
		return nil
	})
	if err != nil {
		res.Status, res.Error, res.Cause = "unknown", "registry_unavailable", nil
	} else if runErr == nil {
		task.Remember(result)
	}
	if res.Status == "failed" {
		h.keepEngineWords(res.ProcessID, task.EngineWords())
	}
	if res.Status == "succeeded" {
		task.Record.Answer(result)
	}
	var cause json.RawMessage
	if res.Cause != nil {
		cause, _ = json.Marshal(res.Cause)
	}
	task.Record.End(res.Status, res.Error, cause)
	return res
}

// hostShell refuses every way in for an Actor with a host shell but a turn
// of the operator's own foreground session, before anything starts. The
// reason names what was refused: message for another Actor's message,
// board for board work, handoff for a capture, check or review, foreground
// for any other way in, and instances for an Actor that may run more than
// one task at once.
// Satisfies: S1.21.5.
func (q taskRequest) hostShell(a agent.Actor, from *messenger) error {
	refuse := func(reason string) error { return driver.Fail("host_shell_refused", reason) }
	switch {
	case from != nil:
		return refuse("message")
	case q.Scope != "":
		return refuse("board")
	case q.CaptureChanges || q.VerifyChanges || q.Review != nil || q.Previous != "":
		return refuse("handoff")
	case q.session == nil || q.session.operator == nil:
		return refuse("foreground")
	case q.session.instances || a.Capacity() > 1:
		return refuse("instances")
	}
	return nil
}
