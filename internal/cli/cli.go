// Package cli is the thin command-line layer over rentbook's core packages.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/fixtures"
)

// Version is set at build time with -ldflags "-X github.com/ipramono/rentbook/internal/cli.Version=...".
var Version = ""

const usage = `usage: rentbook <command> [flags]

commands:
  version                      print the version
  fixtures gen --out DIR       generate fake exports + golden labels
`

// Run executes the CLI and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, "rentbook", version())
	case "fixtures":
		err = runFixtures(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "rentbook: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, "rentbook:", err)
		return 1
	}
	return 0
}

func version() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func runFixtures(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "gen" {
		return errors.New("usage: rentbook fixtures gen --out DIR [--seed N] [--config FILE]")
	}
	fs := flag.NewFlagSet("fixtures gen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seed := fs.Uint64("seed", 1, "random seed (same seed, identical output)")
	out := fs.String("out", "", "output directory (required)")
	cfgPath := fs.String("config", "examples/config.yaml", "config describing the fake accounts")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("fixtures gen: --out is required")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	res, err := fixtures.Generate(cfg, *seed, *out)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %d export files, %d rows (%d distinct transactions) + golden.csv, decisions.yaml to %s\n",
		len(res.Files), res.Rows, res.Txns, *out)
	return nil
}
