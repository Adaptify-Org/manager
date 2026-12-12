// Command manager runs the CLI or serves a worker launched by the runtime.
package main

import (
	"context"
	"fmt"
	"os"

	"manager/internal/cli"
	"manager/runtime"
)

func main() {
	args := os.Args[1:]
	var err error
	if len(args) == 2 && args[0] == "__worker" {
		err = runtime.ServeWorker(args[1])
	} else if len(args) == 4 && args[0] == "__mcp" {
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
