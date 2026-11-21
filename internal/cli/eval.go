package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/eval"
	"github.com/ipramono/rentbook/internal/rules"
)

// currentPhase is the highest phase whose golden expectations eval enforces.
const currentPhase = 2

func runEval(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("fixtures", "testdata/fixtures", "fixture directory (exports/, golden.csv, decisions.yaml)")
	cfgPath := fs.String("config", "examples/config.yaml", "config for the fixture accounts")
	rulesPath := fs.String("rules", "examples/rules.yaml", "rules to evaluate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	eng, err := rules.LoadFile(*rulesPath, cfg)
	if err != nil {
		return err
	}
	r, err := eval.Run(context.Background(), cfg, eng, *dir, currentPhase)
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, r)
	if !r.Pass() {
		return errors.New("eval failed")
	}
	return nil
}
