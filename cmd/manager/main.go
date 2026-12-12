// Command manager runs the CLI or serves a worker launched by the runtime.
package main

import (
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
	} else {
		err = cli.Run(args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
