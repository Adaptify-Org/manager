// Command runtime registers teams and controls local workers.
// Satisfies: F1.5.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	agent "agent-runtime"
	"agent-runtime/runtime"
)

const usage = `runtime compose check|config FILE
runtime compose apply|up [--if-revision N] [--foreground] FILE
runtime list | ps
runtime inspect|start|stop|history ACTOR
runtime send ACTOR TEXT
runtime skill ACTOR NAME
runtime call ACTOR SERVICE.TOOL TEXT`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func output(value any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func open() (*runtime.Host, error) {
	home := os.Getenv("AGENT_RUNTIME_HOME")
	if home == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = filepath.Join(base, ".agent-runtime")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return runtime.Open(home, exe)
}

func compose(args []string) error {
	if len(args) < 2 {
		return errors.New(usage)
	}
	action := args[0]
	flags := flag.NewFlagSet("compose", flag.ContinueOnError)
	var expected *uint64
	if action == "up" || action == "apply" {
		flags.Func("if-revision", "expected registry revision", func(s string) error {
			n, err := strconv.ParseUint(s, 10, 64)
			expected = &n
			return err
		})
	}
	var foreground bool
	if action == "up" {
		flags.BoolVar(&foreground, "foreground", false, "stop selected workers at shutdown")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New(usage)
	}
	c, err := agent.Load(flags.Arg(0))
	if err != nil {
		return err
	}
	switch action {
	case "check":
		fmt.Printf("valid: %d roles, %d identities, %d actors, %d starts\n", len(c.Roles), len(c.Identities), len(c.Actors), len(c.Start))
		return nil
	case "config":
		return output(c)
	case "apply", "up":
	default:
		return errors.New(usage)
	}
	host, err := open()
	if err != nil {
		return err
	}
	if action == "apply" {
		revision, err := host.Apply(c, expected)
		if err != nil {
			return err
		}
		return output(map[string]uint64{"revision": revision})
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	processes, err := host.Up(c, expected)
	for _, p := range processes {
		fmt.Println(p.Actor, p.ID, p.Status)
	}
	if !foreground || len(processes) == 0 {
		return err
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	<-ctx.Done()
	for _, p := range processes {
		err = errors.Join(err, host.StopProcess(p.Actor, p.ID))
	}
	return err
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "__worker" && len(args) == 2 {
		return runtime.ServeWorker(args[1])
	}
	if args[0] == "compose" {
		return compose(args[1:])
	}
	n, ok := map[string]int{"list": 1, "ps": 1, "inspect": 2, "history": 2, "start": 2, "stop": 2, "skill": 3, "send": 3, "call": 4}[args[0]]
	if !ok || len(args) < n || (len(args) > n && args[0] != "send" && args[0] != "call") {
		return errors.New(usage)
	}
	host, err := open()
	if err != nil {
		return err
	}
	var name string
	if len(args) > 1 {
		name = args[1]
	}
	var response string
	switch args[0] {
	case "start":
		p, err := host.Start(name)
		if err != nil {
			return err
		}
		fmt.Println(p.Actor, p.ID, p.Status)
		return nil
	case "stop":
		return host.Stop(name)
	case "send":
		response, err = host.Send(name, strings.Join(args[2:], " "))
	case "skill":
		response, err = host.Skill(name, args[2])
	case "call":
		response, err = host.Call(name, args[2], strings.Join(args[3:], " "))
	default:
		r, err := host.Snapshot()
		if err != nil {
			return err
		}
		if args[0] == "list" {
			return output(r)
		}
		if args[0] == "ps" {
			for _, p := range r.Processes {
				if p.Status == "running" || p.Status == "starting" {
					fmt.Println(p.Actor, p.ID, p.Status)
				}
			}
			return nil
		}
		a, ok := r.Actors[name]
		if !ok {
			return fmt.Errorf("unknown actor %q", name)
		}
		if args[0] == "inspect" {
			return output(map[string]any{"name": name, "actor": a, "access": r.AccessFor(name), "revision": r.Revision, "process": r.Live(name)})
		}
		history := []runtime.Process{}
		for _, p := range r.Processes {
			if p.Actor == name {
				history = append(history, p)
			}
		}
		return output(history)
	}
	if err != nil {
		return err
	}
	fmt.Println(response)
	return nil
}
