// Satisfies: S2.7.6.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"manager/internal/project"
	"manager/runtime"
)

// A local selection, never an Actor identity or a persisted session grant.
// A label is only a way to find the registry at selection time.
type partnerTeam struct {
	project.Project
	dirInfo  os.FileInfo
	revision uint64
}

var errTeamUnavailable = errors.New("team unavailable or changed; select it again with /team NAME")

func selectPartnerTeam(target string) (*partnerTeam, error) {
	p, err := selectProject(target)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(p.Dir)
	if err != nil || !info.IsDir() {
		return nil, errTeamUnavailable
	}
	team := &partnerTeam{Project: p, dirInfo: info}
	r, err := team.snapshot()
	if err != nil {
		return nil, err
	}
	team.revision = r.Revision
	return team, nil
}

// Re-read leases, permissions and local readiness at call time. Never use
// the dashboard cursor, saved Actor preference or an untrusted tool argument.
func (team *partnerTeam) snapshot() (runtime.Registry, error) {
	var empty runtime.Registry
	home, err := managerHome()
	if err != nil || project.CheckHome(home) != nil {
		return empty, errTeamUnavailable
	}
	dir := filepath.Join(home, team.ID)
	if team.ID == "legacy" {
		dir = home
	}
	info, err := os.Lstat(dir)
	if err != nil || !os.SameFile(info, team.dirInfo) {
		return empty, errTeamUnavailable
	}
	file, err := os.Lstat(filepath.Join(dir, "registry.json"))
	if err != nil || !file.Mode().IsRegular() {
		return empty, errTeamUnavailable
	}
	r, err := runtime.ReadStatus(dir)
	if err != nil || len(r.Actors) == 0 {
		return empty, errTeamUnavailable
	}
	sessions, err := openSessions(dir)
	if err != nil {
		return empty, errTeamUnavailable
	}
	archived, err := archiveState(team.Project, r, sessions)
	if err != nil || archived {
		return empty, errTeamUnavailable
	}
	return r, nil
}

// Deliberately do not serialize actorStatus, a registry, or driver errors.
type partnerActor struct {
	Actor    string `json:"actor"`
	State    string `json:"state"`
	Active   int    `json:"active"`
	Capacity int    `json:"capacity"`
	Pending  int    `json:"pending_permissions"`
}

func (team *partnerTeam) status(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	r, err := team.snapshot()
	if err != nil || r.Revision != team.revision {
		return "", errTeamUnavailable
	}
	rows := (viewOptions{}).rows(team.Project, r, nil, false)
	actors := make([]partnerActor, 0, len(rows))
	for _, row := range rows {
		actors = append(actors, partnerActor{Actor: row.Actor, State: row.dashboardState(), Active: row.Active, Capacity: row.Capacity, Pending: len(row.Pending)})
	}
	data, err := json.Marshal(actors)
	if err != nil || len(data) > 64<<10 {
		return "", errors.New("cannot show full Actor status; open the dashboard")
	}
	return string(data), ctx.Err()
}
