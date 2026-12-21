package cli

import (
	"errors"
	"fmt"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// Project history is append-only. Retain per-Process cursors only while
// their tasks are active, even for an indefinitely running observer.
type eventFeed struct {
	offset int
	active map[string]eventCursor
}

func (o options) collectEvents(feeds map[string]*eventFeed, since time.Time) ([]event, bool, error) {
	live := o.action == "events"
	selected := o.process != "" || o.request != ""
	var events []event
	var found, finished bool
	var problem error
	err := o.snapshots(func(team project.Project, r runtime.Registry) {
		if len(o.args) == 1 {
			if _, ok := r.Actors[o.args[0]]; !ok {
				problem = fmt.Errorf("unknown actor %q", o.args[0])
				return
			}
		}
		feed := feeds[team.ID]
		if feed == nil {
			feed = &eventFeed{active: map[string]eventCursor{}}
			feeds[team.ID] = feed
		}
		for i := range r.Processes {
			p := &r.Processes[i]
			if len(o.args) == 1 && p.Actor != o.args[0] || o.process != "" && p.ID != o.process ||
				o.request != "" && p.RequestID != o.request {
				continue
			}
			if selected && found {
				problem = errors.New("ambiguous ID, select one project with -p or -f")
				return
			}
			found = true
			seen := feed.active[p.ID]
			if seen == nil {
				if i < feed.offset || live && !selected && p.Ended != nil && p.Ended.Before(since) {
					continue
				}
				seen = eventCursor{}
				feed.active[p.ID] = seen
			}
			for _, e := range seen.next(p, !live) {
				if live {
					e.Project, e.ProjectID = team.Name, team.ID
				}
				events = append(events, e)
			}
			if p.Ended != nil {
				delete(feed.active, p.ID)
				finished = selected
			}
		}
		feed.offset = len(r.Processes)
	})
	if err != nil || problem != nil {
		return nil, false, errors.Join(err, problem)
	}
	if o.process != "" && !found {
		return nil, false, errors.New("unknown Process")
	}
	return events, finished, nil
}

// Events are projections of the same Process history for logs, events
// and application clients. Counts are cumulative per Process. No raw
// provider events or message bodies go into this stream. Only operator
// logs retain the target of an access request.
type eventCursor map[string]int

func (seen eventCursor) next(p *runtime.Process, permissionTargets bool) []event {
	if seen[p.ID+"/end"] != 0 {
		return nil
	}
	var events []event
	e := event{At: p.Started, Actor: p.Actor, ID: p.ID, Action: "start", RequestID: p.RequestID, InstanceID: p.InstanceID, Account: p.Account, Model: p.Model}
	if seen[p.ID] == 0 {
		e.From, e.ParentID = p.From, p.ParentID
		events = append(events, e)
		seen[p.ID] = 1
	}
	for _, q := range p.Permissions {
		for _, update := range permissionEvents(q) {
			if !permissionTargets {
				update.Target, update.Volume = "", ""
			}
			key := q.ID + "/" + update.Action
			if seen[key] == 0 {
				events = append(events, update)
				seen[key] = 1
			}
		}
	}
	// Exact invocation timestamps are not stored. Observe at poll time
	// or use the completion time when a call finished between polls.
	if u := p.Usage; u != nil {
		for _, tool := range []string{"manager.list", "manager.send", "manager.request", "manager.read", "manager.workspace", "manager.shell", "manager.inbox", "manager.board", "manager.split"} {
			key := p.ID + "/" + tool
			if n := u.Tools[tool]; n > seen[key] {
				call := event{At: time.Now().UTC(), Actor: p.Actor, ID: p.ID, Action: "tool_calls", RequestID: p.RequestID, Tool: tool, Count: n}
				if p.Ended != nil {
					call.At = *p.Ended
				}
				events = append(events, call)
				seen[key] = n
			}
		}
	}
	if p.Ended != nil {
		e.At, e.Action, e.From, e.ParentID = *p.Ended, p.Status, "", ""
		e.Failure, e.Cause = p.Failure, p.Cause
		// A running reading left by a task that never wrote its final
		// counts is no measurement of the task.
		if p.Usage != nil && !p.Usage.Partial {
			e.Tokens, e.CostUSD = p.Usage.Total(), p.Usage.CostUSD
		}
		events = append(events, e)
		seen[p.ID+"/end"] = 1
	}
	return events
}
