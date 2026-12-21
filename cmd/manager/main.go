// Command manager runs the CLI or serves a worker launched by the runtime.
// The same executable starts the CLI, workers and Process-scoped MCP server.
// Satisfies: F1.6, S1.3.2, S1.9.1.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"manager/internal/cli"
	"manager/runtime"
)

func main() {
	if err := closeInherited(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	args := os.Args[1:]
	var err error
	if len(args) == 2 && args[0] == "__worker" {
		err = runtime.ServeWorker(args[1])
	} else if len(args) == 4 && args[0] == "__mcp" {
		// Docker Agent starts stdio MCP in the private per-session directory.
		// Resolve its immutable Process ID once, never the latest Actor task.
		if args[3] == "." {
			wd, problem := os.Getwd()
			if problem != nil || !runtime.ValidProcessID(filepath.Base(wd)) {
				fmt.Fprintln(os.Stderr, "missing task scope")
				os.Exit(1)
			}
			args[3] = filepath.Base(wd)
		}
		var exe string
		if exe, err = os.Executable(); err == nil {
			var host *runtime.Host
			if host, err = runtime.Open(args[1], exe); err == nil {
				// The Claude engine stops its CLI's group with SIGTERM, and a
				// terminal signals its foreground group. Each ends the running
				// shell or development command, then the shell closes as it
				// does at the end of input.
				ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
				err = host.ServeMCP(ctx, args[2], args[3])
				stop()
			}
		}
	} else {
		err = cli.Run(args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// closeInherited marks each inherited descriptor above standard error
// close-on-exec. This process still uses them, but a command it starts gets
// only the files it is handed: the task lease and the ChatGPT folder's lock
// that an engine passes on to Manager's tool server never reach a shell,
// development, terminal or container command, which could unlock them or
// hold them for good.
// Satisfies: F1.19.
func closeInherited() error {
	open, err := os.ReadDir("/dev/fd")
	if err != nil {
		return err
	}
	for _, entry := range open {
		if fd, err := strconv.Atoi(entry.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}
