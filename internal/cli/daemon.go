package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"manager/internal/daemon"
	"manager/internal/project"
)

// The daemon is optional and spans the same home as plain ps.
// Satisfies: F2.11.
func (o options) daemon() error {
	action := "status"
	if len(o.args) == 1 {
		action = o.args[0]
	}
	if len(o.args) > 1 || (action != "start" && action != "status" && action != "stop") {
		return errors.New("use manager daemon start|status|stop [--json]")
	}
	home, err := managerHome()
	if err != nil {
		return err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return err
	}
	status, err := daemon.Query(home, action == "stop")
	if err != nil {
		return err
	}
	if action == "start" && status.State == "stopped" {
		if err := os.MkdirAll(home, 0700); err != nil {
			return err
		}
		if err := project.CheckHome(home); err != nil {
			return err
		}
		launch := background(home, "daemon", "__daemon")
		// A simultaneous start may have acquired the lock first.
		status, err = daemon.Query(home, false)
		if err != nil || status.State != "running" {
			return errors.Join(launch, err, errors.New("daemon unavailable"))
		}
	}
	if o.json {
		return output(status)
	}
	if status.State == "running" {
		fmt.Printf("daemon running (pid %d), %d projects, %d problems\n", status.PID, status.Projects, status.Problems)
	} else {
		fmt.Println("daemon stopped")
	}
	return nil
}

func serveDaemon() error {
	home, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := interrupt()
	defer cancel()
	return daemon.Serve(ctx, home)
}
