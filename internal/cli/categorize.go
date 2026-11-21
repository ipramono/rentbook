package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/sqlite"
)

// common opens config, rules and the database for commands that need all three.
type common struct {
	cfg   *config.Config
	rules *rules.Engine
	st    *sqlite.Store
}

func commonFlags(fs *flag.FlagSet) (cfgPath, rulesPath, dbPath *string) {
	return fs.String("config", defaultConfig, "config file"),
		fs.String("rules", defaultRules, "rules file"),
		fs.String("db", defaultDB, "database file")
}

func openCommon(ctx context.Context, cfgPath, rulesPath, dbPath string) (*common, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	eng, err := rules.LoadFile(rulesPath, cfg)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("no database at %s; run rentbook import first", dbPath)
	}
	st, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	return &common{cfg: cfg, rules: eng, st: st}, nil
}

func runCategorize(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("categorize", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	sum, err := categorize.Run(ctx, c.cfg, c.rules, c.st)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, sum)
	return nil
}

// categorizeIfRules runs categorization after import when a rules file exists.
func categorizeIfRules(ctx context.Context, cfg *config.Config, st store.Store, rulesPath string, stdout io.Writer) error {
	if _, err := os.Stat(rulesPath); err != nil {
		fmt.Fprintf(stdout, "no rules file at %s; skipped categorization\n", rulesPath)
		return nil
	}
	eng, err := rules.LoadFile(rulesPath, cfg)
	if err != nil {
		return err
	}
	sum, err := categorize.Run(ctx, cfg, eng, st)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, sum)
	return nil
}
