// Package usage ranks model tasks by measured consumption. It reads the
// launch snapshot so later edits to a team cannot change attribution.
// Satisfies: F2.8, F2.9, F2.10, F2.16, F2.17.
package usage

import (
	"cmp"
	"slices"
	"time"

	"manager/internal/driver"
	"manager/internal/project"
	"manager/internal/services"
	"manager/runtime"
)

// Report groups usage per project. Live snapshots always include active runs.
type Report struct {
	SampledAt *time.Time `json:"sampled_at,omitempty"`
	Window    *time.Time `json:"watch_started,omitempty"`

	By     string  `json:"by,omitempty"`
	Totals Summary `json:"totals"`
	Actors []Actor `json:"actors"`
	Runs   []Run   `json:"runs,omitempty"`
}

// Actor identifies a registration even when two projects have the same name.
type Actor struct {
	Project   string `json:"project"`
	ProjectID string `json:"project_id"`
	Actor     string `json:"actor,omitempty"`
	Group     string `json:"group,omitempty"`
	Summary
}

// Summary includes coverage so a partial sum cannot be mistaken for a bill.
// Token averages use only runs for which the provider returned counts.
type Summary struct {
	Running        int `json:"running"`
	NoRecord       int `json:"no_usage_record"`
	Invalid        int `json:"invalid_counters"`
	CacheReadRuns  int `json:"cache_read_runs"`
	CacheWriteRuns int `json:"cache_write_runs"`
	ReasoningRuns  int `json:"reasoning_runs"`

	Runs         int   `json:"runs"`
	Failed       int   `json:"failed"`
	Delegated    int   `json:"delegated"`
	PromptBytes  int64 `json:"prompt_bytes"`
	InboxBytes   int64 `json:"inbox_bytes,omitempty"`
	SystemBytes  int64 `json:"system_bytes"`
	SchemaBytes  int64 `json:"schema_bytes"`
	RoleBytes    int64 `json:"role_bytes"`
	HistoryBytes int64 `json:"history_bytes"`

	Repeated    int            `json:"repeated_prompts"`
	TokenRuns   int            `json:"token_runs"`
	CostRuns    int            `json:"cost_runs"`
	ToolRuns    int            `json:"tool_reports"`
	Tokens      *int64         `json:"tokens"`
	Input       *int64         `json:"input"`
	CacheRead   *int64         `json:"cache_read"`
	CacheWrite  *int64         `json:"cache_write"`
	Output      *int64         `json:"output"`
	Reasoning   *int64         `json:"reasoning"`
	Average     *int64         `json:"average_tokens"`
	Peak        *int64         `json:"peak_tokens"`
	PeakProcess string         `json:"peak_process,omitempty"`
	CostUSD     *float64       `json:"estimated_cost_usd"`
	Calls       int            `json:"calls"`
	Tools       map[string]int `json:"tool_calls,omitempty"`
}

// Run exposes task context without returning Role text or request payloads.
type Run struct {
	TokenStatus  string       `json:"token_status"`
	NonCached    *int64       `json:"input_excluding_cache_reads,omitempty"`
	Context      []Component  `json:"context,omitempty"`
	ContextTotal *ContextSize `json:"context_total,omitempty"`
	ElapsedMS    *int64       `json:"elapsed_ms,omitempty"`
	Deadline     *time.Time   `json:"deadline,omitempty"`

	Project    string        `json:"project"`
	ProjectID  string        `json:"project_id"`
	Actor      string        `json:"actor"`
	Identity   string        `json:"identity"`
	Role       string        `json:"role"`
	Revision   uint64        `json:"revision"`
	Process    string        `json:"process"`
	ParentID   string        `json:"parent_id,omitempty"`
	From       string        `json:"from,omitempty"`
	Thread     string        `json:"thread,omitempty"`
	RequestID  string        `json:"request_id"`
	SessionID  string        `json:"session_id,omitempty"`
	Started    time.Time     `json:"started"`
	DurationMS *int64        `json:"duration_ms,omitempty"`
	Status     string        `json:"status"`
	Failure    string        `json:"failure,omitempty"`
	Cause      *driver.Cause `json:"cause,omitempty"`
	Driver     string        `json:"driver"`
	Account    string        `json:"account,omitempty"`
	Model      string        `json:"model,omitempty"`
	Connection string        `json:"connection,omitempty"`
	// Checks is what a succeeded review answered for its candidate:
	// passed or checks_failed after its project's gate, not_run without
	// one. A send's review that its gate failed keeps it too.
	Checks string `json:"checks,omitempty"`
	// Gate is what that gate did: whether it ran, how it ended and the
	// end of its output, as data.
	Gate *services.Gate `json:"gate,omitempty"`
	// Copy is the regular development copy the run's first shell command
	// kept behind its branch, as the task's result names it.
	Copy   *services.Copy `json:"copy,omitempty"`
	Tokens *int64         `json:"tokens"`
	Usage  *driver.Usage  `json:"usage,omitempty"`
}

func add[T int64 | float64](sum **T, n *T) {
	if n != nil {
		if *sum == nil {
			*sum = new(T)
		}
		**sum += *n
	}
}

func (s *Summary) count(p runtime.Process, total *int64) {
	s.Runs++
	if p.Status == "running" || p.Status == "starting" {
		s.Running++
	}
	if p.From != "" {
		s.Delegated++
	}
	if p.Status == "failed" || p.Status == "exited" {
		s.Failed++
	}
	u := p.Usage
	if u == nil {
		s.NoRecord++
		return
	}
	s.PromptBytes += int64(u.PromptBytes)
	s.InboxBytes += int64(u.InboxBytes)
	s.SystemBytes += int64(u.SystemBytes)
	s.SchemaBytes += int64(u.SchemaBytes)
	s.RoleBytes += int64(u.RoleBytes)
	s.HistoryBytes += int64(u.HistoryBytes)
	if u.Repeated {
		s.Repeated++
	}
	if u.Tools != nil {
		s.ToolRuns++
		for name, n := range u.Tools {
			if s.Tools == nil {
				s.Tools = make(map[string]int)
			}
			s.Tools[name] += n
			s.Calls += n
		}
	}
	// A running task's counts are partial. Totals, averages and peaks wait
	// for the provider's final counts.
	if p.Status == "running" || p.Status == "starting" {
		return
	}
	if u.InvalidCounters {
		s.Invalid++
	}
	if u.CostUSD != nil {
		s.CostRuns++
		add(&s.CostUSD, u.CostUSD)
	}
	if t := u.Tokens; t != nil {
		s.TokenRuns++
		if t.CacheRead != nil {
			s.CacheReadRuns++
		}
		if t.CacheWrite != nil {
			s.CacheWriteRuns++
		}
		if t.Reasoning != nil {
			s.ReasoningRuns++
		}
		add(&s.Tokens, total)
		add(&s.Input, &t.Input)
		add(&s.Output, &t.Output)
		add(&s.CacheRead, t.CacheRead)
		add(&s.CacheWrite, t.CacheWrite)
		add(&s.Reasoning, t.Reasoning)
		average := *s.Tokens / int64(s.TokenRuns)
		s.Average = &average
		if s.Peak == nil || *total > *s.Peak {
			s.Peak, s.PeakProcess = total, p.ID
		}
	}
}

func describe(project project.Project, p runtime.Process) Run {
	a := p.Definition
	run := Run{
		Project: project.Name, ProjectID: project.ID, Actor: p.Actor, Identity: a.Identity, Role: a.Role,
		Revision: p.Revision, Process: p.ID, ParentID: p.ParentID, From: p.From, Thread: p.Thread, RequestID: p.RequestID,
		Started: p.Started, Status: p.Status, Failure: p.Failure, Cause: p.Cause, Driver: a.Agent.Driver, Model: p.ResolvedModel(), Account: p.Account,
		Connection: p.Connection, SessionID: p.SessionID, Usage: p.Usage, Deadline: p.Deadline,
	}
	run.account()
	run.Copy = p.Copy
	if p.Handoff != nil {
		run.Checks, run.Gate = p.Handoff.Checks, p.Handoff.Gate
	}
	if p.Ended != nil && p.Status != "exited" {
		ms := p.Ended.Sub(p.Started).Milliseconds()
		run.DurationMS = &ms
	}
	return run
}

// Include scans one registry once. Count each task once, including delegated
// requests, failed output validation and old runs without counters.
func (r *Report) Include(project project.Project, reg runtime.Registry, since time.Time, details bool, match func(runtime.Process) bool) {
	indices := make(map[string]int)
	var parents lineage
	if r.By == "workflow" || r.By == "request" {
		parents = index(reg)
	}
	for _, p := range reg.Processes {
		a := p.Definition
		if p.RequestID == "" || a.Agent.Driver == "echo" || p.Started.Before(since) || !match(p) {
			continue
		}
		key := parents.group(p, r.By)
		index, found := indices[key]
		if !found {
			index = len(r.Actors)
			indices[key] = index
			group := Actor{Project: project.Name, ProjectID: project.ID, Actor: p.Actor}
			if r.By != "" && r.By != "actor" {
				group.Actor, group.Group = "", key
			}
			r.Actors = append(r.Actors, group)
		}
		if u := p.Usage; u != nil && u.Partial && p.Status != "running" && p.Status != "starting" {
			// A task that ended without its final write left only a running
			// reading. Its tokens and cost are unknown, not reported.
			gap := *u
			gap.Tokens, gap.CostUSD = nil, nil
			p.Usage = &gap
		}
		total := p.Usage.Total()
		r.Actors[index].count(p, total)
		r.Totals.count(p, total)
		if details || (r.SampledAt != nil && (p.Status == "running" || p.Status == "starting")) {
			r.Runs = append(r.Runs, describe(project, p))
		}
	}
}

func rank(n *int64) int64 {
	if n == nil {
		return -1
	}
	return *n
}

// Rank puts the heaviest consumers first and unmeasured runs last.
func (r *Report) Rank() {
	slices.SortFunc(r.Actors, func(a, b Actor) int {
		return cmp.Or(cmp.Compare(rank(b.Tokens), rank(a.Tokens)), cmp.Compare(a.Project, b.Project),
			cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Actor, b.Actor), cmp.Compare(a.Group, b.Group))
	})
	slices.SortStableFunc(r.Runs, func(a, b Run) int {
		return cmp.Or(cmp.Compare(rank(b.Tokens), rank(a.Tokens)), b.Started.Compare(a.Started))
	})
}
