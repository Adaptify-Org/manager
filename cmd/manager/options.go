package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"manager/internal/project"
	"manager/runtime"
)

// File references and project selection are independent of Actor names.
// Satisfies: F2.1, F2.2.
type options struct {
	action                           string
	args                             []string
	file                             string
	name                             string
	json, legacy, foreground, follow bool
	expected                         *uint64
}

func (o *options) flags(f *flag.FlagSet) {
	f.Usage = func() {}
	f.StringVar(&o.name, "project", o.name, "named project")
	f.StringVar(&o.name, "p", o.name, "named project")
	f.BoolVar(&o.legacy, "legacy", o.legacy, "address the original unscoped registry")
	f.BoolVar(&o.json, "json", o.json, "machine-readable output")
	f.StringVar(&o.file, "file", o.file, "team file")
	if o.action == "logs" {
		f.BoolVar(&o.follow, "f", false, "follow new lifecycle events")
		f.BoolVar(&o.follow, "follow", false, "follow new lifecycle events")
	} else {
		f.StringVar(&o.file, "f", o.file, "team file")
	}
	if o.action == "up" {
		f.BoolVar(&o.foreground, "foreground", false, "stop newly launched workers on exit")
	}
	if o.action == "up" || o.action == "apply" || o.action == "plan" {
		f.Func("if-revision", "expected registry revision", func(s string) error {
			n, err := strconv.ParseUint(s, 10, 64)
			o.expected = &n
			return err
		})
	}
}

// Flags before the verb apply to the project. Each verb then handles its
// options. Stop parsing at message text, which may itself begin with a dash.
func parse(args []string) (options, error) {
	var o options
	var compose bool
	for {
		f := flag.NewFlagSet("manager", flag.ContinueOnError)
		o.flags(f)
		if err := f.Parse(args); err != nil {
			return o, err
		}
		args = f.Args()
		if o.action != "" {
			break
		}
		if len(args) == 0 || args[0] == "help" {
			return o, flag.ErrHelp
		}
		o.action, args = args[0], args[1:]
		if compose {
			switch o.action {
			case "up", "plan", "check", "config", "apply", "down":
			default:
				return o, errors.New(usage)
			}
		} else if o.action == "compose" {
			// Also accept the familiar "compose -f FILE up" order.
			compose, o.action = true, ""
		}
	}
	if o.legacy && o.name != "" {
		return o, errors.New("choose --legacy or --project")
	}
	switch o.action {
	case "up", "plan", "check", "config", "apply":
		// Names cannot contain a dot. Keep FILE.yaml working for existing scripts.
		if o.file == "" && len(args) > 0 && (strings.HasSuffix(args[0], ".yaml") || strings.HasSuffix(args[0], ".yml")) {
			o.file, args = args[0], args[1:]
		}
		if o.action != "up" && o.action != "plan" && len(args) != 0 {
			return o, errors.New(usage)
		}
	case "logs":
		if len(args) == 2 && (args[1] == "-f" || args[1] == "--follow") {
			o.follow, args = true, args[:1]
		}
	}
	if o.file == "" {
		o.file = "compose.yaml"
	}
	o.args = args
	return o, nil
}

// Keep existing workers reachable without moving any registry or socket.
func managerHome() (string, error) {
	for _, key := range []string{"MANAGER_HOME", "AGENT_RUNTIME_HOME"} {
		if home := os.Getenv(key); home != "" {
			return home, nil
		}
	}
	base, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	home := filepath.Join(base, ".manager")
	for _, dir := range []string{home, filepath.Join(base, ".agent-runtime")} {
		_, err := os.Stat(filepath.Join(dir, "registry.json"))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return home, nil
}

func (o options) project() (project.Project, error) {
	home, err := managerHome()
	if err != nil {
		return project.Project{}, err
	}
	if o.legacy {
		return project.Project{Name: "legacy", Dir: home}, nil
	}
	return project.Resolve(home, o.file, o.name)
}

func open(p project.Project) (*runtime.Host, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return runtime.Open(p.Dir, exe)
}
