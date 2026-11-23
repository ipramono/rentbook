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
  serve                        open the review UI in your browser (this computer only)
  import [--account id] FILES  import bank/card CSV exports (dedupes overlaps)
  rules check                  validate the rules file (and usage, if a database exists)
  categorize                   re-run rules over all transactions (after editing rules)
  status [--quarter Q]         what's imported, what needs review, what may be missing
  review --quarter Q [--all]   resolve rows that need you, one at a time
  suggest [--dry-run]          optional: ask Claude about rows no rule matched (redacted; off by default)
  context                      write the redacted bookkeeping context for a Claude Project
  denylist                     regenerate and show the automatic deny-list (also runs on import)
  export --quarter Q           write sheet-ready ledger and totals CSVs
  reconcile --quarter Q        card payments matched to checking; what is unmatched
  compare --quarter Q          diff the tool's books against the hand-made sheet tabs
  adopt-sheet --quarter Q      take your decisions from the hand-made sheet tabs (preview; --yes saves)
  close --quarter Q            mark a quarter closed (refuses while rows need review)
  trim [--yes]                 remove stored rows dated before books_start
  report annual --year Y       property x quarter x category summary CSV
  eval                         score the pipeline against the fixtures' golden labels
  fixtures gen --out DIR       generate fake exports + golden labels
`

// Run executes the CLI and returns the process exit code. stdin is read only
// by interactive commands (review).
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, "rentbook", version())
	case "import":
		err = runImport(args[1:], stdout, stderr)
	case "rules":
		err = runRules(args[1:], stdout, stderr)
	case "categorize":
		err = runCategorize(args[1:], stdout, stderr)
	case "review":
		err = runReview(args[1:], stdin, stdout, stderr)
	case "export":
		err = runExport(args[1:], stdout, stderr)
	case "compare":
		err = runCompare(args[1:], stdout, stderr)
	case "adopt-sheet":
		err = runAdoptSheet(args[1:], stdout, stderr)
	case "reconcile":
		err = runReconcile(args[1:], stdout, stderr)
	case "close":
		err = runClose(args[1:], stdout, stderr)
	case "serve":
		err = runServe(args[1:], stdout, stderr)
	case "trim":
		err = runTrim(args[1:], stdout, stderr)
	case "context":
		err = runContext(args[1:], stdout, stderr)
	case "report":
		err = runReport(args[1:], stdout, stderr)
	case "eval":
		err = runEval(args[1:], stdout, stderr)
	case "status":
		err = runStatus(args[1:], stdout, stderr)
	case "suggest":
		err = runSuggest(args[1:], stdout, stderr)
	case "denylist":
		err = runDenylist(args[1:], stdout, stderr)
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
