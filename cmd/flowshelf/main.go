// Command flowshelf runs the FlowShelf archive server.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/xypep/flowshelf/internal/config"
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
	configPath := fs.String("config", "", "path to the TOML config file (default "+config.DefaultConfigPath+", optional)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "flowshelf %s\n", version.Version)
		return 0
	}
	cfg, err := config.Load(*configPath, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "flowshelf %s: configuration ok (access_mode=%s, registration=%s, data_dir=%s)\n",
		version.Version, cfg.AccessMode, cfg.Registration, cfg.DataDir)
	return 0
}
