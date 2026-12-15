package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"manager/internal/driver"
	"manager/runtime"
)

// Application calls exchange a single JSON document in each direction.
// Connection checks never print provider output, including on failure. A
// connection login hands the operator's terminal to the engine's own setup.
// Satisfies: F1.7, F1.8, F1.10, S1.10.1.
func (o options) task() error {
	if o.action == "run" && (!o.json || len(o.args) != 1) {
		return errors.New("use manager run ACTOR --json with a request on stdin")
	}
	if o.action == "connection" && !(len(o.args) == 1 && o.args[0] == "path" || len(o.args) == 2 && (o.args[0] == "check" || o.args[0] == "login")) {
		return errors.New("use manager connection path, manager connection check ACTOR or manager connection login ACCOUNT")
	}
	ctx, cancel := interrupt()
	defer cancel()
	p, err := o.project()
	var h *runtime.Host
	if err == nil {
		h, err = open(p)
	}
	if o.action == "connection" {
		if err != nil {
			return err
		}
		if o.args[0] == "path" {
			fmt.Println(filepath.Join(p.Dir, "connections.yaml"))
			return nil
		}
		if o.args[0] == "login" {
			if err := driver.SignIn(p.Dir, o.args[1], os.Environ(), os.Stdin, os.Stdout, os.Stderr); err != nil {
				return connectionError(err)
			}
			fmt.Println("ready")
			return nil
		}
		if err := h.CheckConnection(ctx, o.args[1]); err != nil {
			return connectionError(err)
		}
		fmt.Println("ready")
		return nil
	}
	res := runtime.TaskResponse{Status: "refused", Error: "registry_unavailable"}
	if err == nil {
		res = h.RunTask(ctx, o.args[0], os.Stdin)
	}
	if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
		return err
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}

// connectionError is a failed connection check or login as a person reads
// it: the code, its cause and, when Manager knows it, what to do instead.
// Satisfies: F1.10.
func connectionError(err error) error {
	text := err.Error() + driver.CauseOf(err).Text()
	if _, next := refusalParts(err.Error(), driver.CauseOf(err)); next != "" {
		text += ": " + next
	}
	return errors.New(text)
}

// The application takes a recorded candidate as one new file. Like run, the
// command answers in one JSON object. No model tool reaches it.
// Satisfies: S1.21.2.
func (o options) candidate() error {
	res := runtime.CandidateResponse{Status: "refused", Error: "invalid_request"}
	if len(o.args) == 2 {
		res.Error = "registry_unavailable"
		p, err := o.project()
		home, problem := managerHome()
		if err == nil && problem == nil {
			res = runtime.HandOver(home, p.Dir, o.args[0], o.args[1])
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
		return err
	}
	if res.Error == "invalid_request" {
		return errors.New("use manager candidate CANDIDATE FILE")
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}
