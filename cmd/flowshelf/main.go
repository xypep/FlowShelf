// Command flowshelf runs the FlowShelf archive server.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/xypep/flowshelf/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the testable entry point; it returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("flowshelf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "flowshelf %s\n", version.Version)
		return 0
	}
	fmt.Fprintf(stdout, "flowshelf %s\n", version.Version)
	return 0
}
