// Use the same entry point as `manager harness` from a source checkout.
package main

import (
	"fmt"
	"os"

	"manager/internal/direct"
)

func main() {
	if err := direct.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
