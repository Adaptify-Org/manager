package cli

import (
	"errors"
	"fmt"

	"manager/internal/project"
	"manager/runtime"
)

// Preserve stop ACTOR for resident workers. Never reinterpret an old
// Process ID as permission to stop the Actor's current task.
func (o options) stopID(target string) error {
	selected, err := o.project()
	if err != nil {
		return err
	}
	var owner project.Project
	var actor, request string
	var localActor, ambiguous bool
	err = o.snapshots(func(team project.Project, r runtime.Registry) {
		if team.ID == selected.ID {
			_, localActor = r.Actors[target]
		}
		for _, p := range r.Processes {
			if p.ID == target {
				ambiguous = actor != ""
				owner, actor, request = team, p.Actor, p.RequestID
			}
		}
	})
	if err != nil {
		return err
	}
	if ambiguous || actor != "" && localActor && o.request == "" {
		return errors.New("ambiguous Process ID")
	}
	if actor == "" {
		if !localActor || o.request != "" {
			return errors.New("unknown Process")
		}
		owner = selected
	}
	h, err := open(owner)
	if err != nil {
		return err
	}
	if actor == "" {
		return h.Stop(target)
	}
	ctx, cancel := interrupt()
	defer cancel()
	status, err := h.StopID(ctx, actor, target, o.request)
	if err != nil {
		return err
	}
	if o.json {
		return output(runtime.TaskResponse{ProcessID: target, RequestID: request, Status: status})
	}
	fmt.Println(actor, target, status)
	return nil
}
