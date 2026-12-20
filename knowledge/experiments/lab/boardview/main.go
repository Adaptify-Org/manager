// Read one explicitly selected named team's Board. No inbox replay, cursor
// updates, subscriptions, provider calls or changes to the installed Manager.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"manager/internal/project"
	"manager/runtime"
)

func main() {
	if len(os.Args) != 5 || !snapshot(os.Args[1], os.Args[2], os.Args[3], os.Args[4]) {
		fmt.Fprintln(os.Stderr, "Board unavailable for this selection")
		os.Exit(1)
	}
}

func snapshot(team, actor, work, id string) bool {
	home := os.Getenv("MANAGER_HOME")
	if home == "" {
		home = os.Getenv("AGENT_RUNTIME_HOME")
	}
	if home == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		home = filepath.Join(base, ".manager")
	}
	p, err := project.Resolve(home, "", team)
	if err != nil || team == "" || project.CheckHome(p.Dir) != nil {
		return false
	}
	if id == "shared" {
		id = fmt.Sprintf("%x", sha256.Sum256([]byte("manager-shared-v1:"+p.ID+":"+work)))
	}
	addr, err := runtime.BoardAddress(work, id)
	if err != nil {
		return false
	}
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return false
	}
	host, err := runtime.Open(p.Dir, "/unused")
	if err != nil {
		return false
	}
	box := host.OpenInbox(&r, actor)
	if !box.SupportsBoard() {
		return false
	}
	view, err := box.BoardSnapshot(addr)
	if err != nil {
		return false
	}
	return json.NewEncoder(os.Stdout).Encode(view) == nil
}
