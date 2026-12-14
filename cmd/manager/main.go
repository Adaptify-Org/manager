// Command manager runs the CLI or serves a worker launched by the runtime.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"manager/internal/cli"
	"manager/runtime"
)

func main() {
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
				err = host.ServeMCP(context.Background(), args[2], args[3])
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
