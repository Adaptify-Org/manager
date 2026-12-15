package cli

import (
	"errors"
	"fmt"

	"manager/internal/project"
	"manager/runtime"
)

type permissionFlags struct {
	request, confirm string
	runScope, always bool
}

func targetLabel(q runtime.Permission) string {
	if q.Tool == "manager.shell" {
		return q.Project + " " + q.Volume + ":" + q.Target + ":" + q.Mode + " (whole checkout)"
	}
	if q.Tool == "manager.mount" {
		return q.Volume + ":" + q.Mount + ":ro for " + q.Target
	}
	if q.Volume != "" {
		return q.Volume + ":" + q.Target
	}
	return q.Target
}

type permissionRow struct {
	Project   string            `json:"project"`
	ProjectID string            `json:"project_id"`
	Preview   *runtime.Override `json:"preview,omitempty"`
	runtime.Permission
}

func (row permissionRow) requester() string {
	if row.Account != "" {
		return fmt.Sprintf("%s (%s, %s)", row.Actor, row.Account, row.Model)
	}
	return row.Actor
}

// Permission commands resolve an exact ID, refusing ambiguous or missing
// matches. A single application turn can ask for its own pending items.
// Satisfies: F2.18.
func (o options) permissions() error {
	list := o.action == "permissions"
	if list && len(o.args) != 0 || !list && (len(o.args) != 1 || o.args[0] == "") ||
		o.always && o.runScope || !o.always && o.confirm != "" {
		return errors.New("use permissions [--all], approve ID [--run | --always [--confirm HASH]], deny ID or revoke ID")
	}
	rows := []permissionRow{}
	var owner project.Project
	err := o.snapshots(func(p project.Project, r runtime.Registry) {
		for _, q := range r.Permissions(o.all) {
			if o.request != "" && q.RequestID != o.request || !list && q.ID != o.args[0] {
				continue
			}
			row := permissionRow{Project: p.Name, ProjectID: p.ID, Permission: q}
			if q.State == "pending" {
				diff := q.Preview()
				row.Preview = &diff
			}
			owner = p
			rows = append(rows, row)
		}
	})
	if err != nil {
		return err
	}
	if list {
		if o.json {
			return output(rows)
		}
		if len(rows) == 0 {
			fmt.Println("No matching permission requests or active grants.")
		}
		// The model chose the target and the reason; the operator decides
		// on what this list shows, so each field shows in visible form.
		for _, row := range rows {
			fmt.Printf("%s  %s  %s  %s → %s  %s  %s %s  process=%s\n", visible(row.ID), visible(row.Project), visible(row.Tool),
				visible(row.requester()), visible(targetLabel(row.Permission)), visible(row.Reason), row.State, row.Scope, visible(row.Process))
		}
		return nil
	}
	if len(rows) != 1 {
		return errors.New("expected one active permission ID, use manager permissions or select a project with -p")
	}
	row := rows[0]
	decision := o.action
	if decision == "approve" {
		decision = "once"
		if o.runScope {
			decision = "run"
		} else if o.always {
			decision = "always"
			if row.Preview == nil {
				return errors.New("permission is no longer pending")
			}
			if o.confirm == "" {
				if o.json {
					return output(row)
				}
				fmt.Printf("Private configuration in %s, only %s → %s\n%s\n%s\n", visible(owner.Name), visible(row.requester()), visible(targetLabel(row.Permission)),
					visible(row.Preview.File), visibleLines(row.Preview.Content))
				fmt.Printf("To approve, run manager approve %s --always --confirm %s\n", row.ID, row.Preview.Confirm)
				return nil
			}
		}
	}
	host, err := open(owner)
	if err != nil {
		return err
	}
	q, err := host.Decide(row.ID, o.request, decision, o.confirm)
	if err != nil {
		return err
	}
	if o.json {
		return output(q)
	}
	fmt.Println(q.ID, q.State, q.Scope)
	return nil
}

func permissionEvents(q runtime.Permission) []event {
	e := event{At: q.Created, Actor: q.Actor, ID: q.Process, Action: "permission_pending", RequestID: q.RequestID,
		Permission: q.ID, Target: q.Target, Tool: q.Tool, Volume: q.Volume}
	out := []event{e}
	if q.Decided != nil && q.Scope != "" {
		e.At, e.Action, e.Scope = *q.Decided, "permission_approved", q.Scope
		out = append(out, e)
	}
	if q.Closed != nil {
		e.At, e.Action = *q.Closed, "permission_"+q.State
		out = append(out, e)
	}
	return out
}
