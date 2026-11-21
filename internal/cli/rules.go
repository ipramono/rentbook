package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/sqlite"
)

const defaultRules = "private/rules.yaml"

func runRules(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "check" {
		return errors.New("usage: rentbook rules check [--rules FILE] [--config FILE] [--db FILE]")
	}
	fs := flag.NewFlagSet("rules check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rulesPath := fs.String("rules", defaultRules, "rules file")
	cfgPath := fs.String("config", defaultConfig, "config file")
	dbPath := fs.String("db", defaultDB, "database; if it exists, also report rules that match nothing")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	e, err := rules.LoadFile(*rulesPath, cfg)
	if err != nil {
		return err
	}
	ids := e.RuleIDs()
	fmt.Fprintf(stdout, "%s: %d rules OK\n", *rulesPath, len(ids))

	if _, err := os.Stat(*dbPath); err != nil {
		return nil // no database yet: lint only
	}
	ctx := context.Background()
	st, err := sqlite.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	txns, err := st.Transactions(ctx, store.Filter{})
	if err != nil {
		return err
	}
	inputs := make([]rules.Input, len(txns))
	for i, t := range txns {
		inputs[i] = rules.Input{AccountID: t.AccountID, Amount: t.Amount, DescNorm: t.DescriptionNorm}
	}
	usage, conflicts := e.Usage(inputs)
	unused := 0
	for _, id := range ids {
		if usage[id] == 0 {
			if unused == 0 {
				fmt.Fprintf(stdout, "rules matching none of the %d stored transactions:\n", len(txns))
			}
			fmt.Fprintln(stdout, "  ", id)
			unused++
		}
	}
	if unused == 0 {
		fmt.Fprintf(stdout, "every rule matches at least one of the %d stored transactions\n", len(txns))
	}
	if conflicts > 0 {
		fmt.Fprintf(stdout, "%d transaction(s) hit a rule conflict and will go to review\n", conflicts)
	}
	return nil
}
