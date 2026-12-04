package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/denyfiles"
	"github.com/ipramono/rentbook/internal/importer"
	"github.com/ipramono/rentbook/internal/store/sqlite"
)

const (
	defaultConfig = "private/config.yaml"
	defaultDB     = "private/rentbook.db"
)

func runImport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	account := fs.String("account", "", "account id (default: detect from file name)")
	cfgPath := fs.String("config", defaultConfig, "config file")
	dbPath := fs.String("db", defaultDB, "database file")
	rulesPath := fs.String("rules", defaultRules, "rules file; categorize after import if it exists")
	denyDir := fs.String("denylist-dir", "private", "where the deny-list files live; the automatic list is refreshed if this directory exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	files := fs.Args()
	if len(files) == 0 {
		return errors.New("usage: rentbook import [--account id] [--config FILE] [--db FILE] FILE [FILE ...]")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o700); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := sqlite.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	failed := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintln(stderr, "rentbook:", err)
			failed++
			continue
		}
		rep, err := importer.ImportFile(ctx, cfg, st, *account, f, data, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "rentbook: %s: not imported:\n%v\n", filepath.Base(f), err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "%s -> %s: %d read, %d new, %d already present",
			rep.File, rep.AccountID, rep.Stats.Read+rep.Skipped, rep.Stats.New, rep.Stats.Present)
		if rep.Skipped > 0 {
			fmt.Fprintf(stdout, ", %d before the books start (skipped)", rep.Skipped)
		}
		fmt.Fprintln(stdout)
		for _, w := range rep.Warnings {
			fmt.Fprintln(stdout, "  warning:", w)
		}
	}
	if failed < len(files) {
		if err := categorizeIfRules(ctx, cfg, st, *rulesPath, stdout); err != nil {
			return err
		}
		if info, err := os.Stat(*denyDir); err == nil && info.IsDir() {
			added, total, err := denyfiles.RefreshAuto(ctx, cfg, st, *denyDir)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "deny-list: %d automatic entries (%d new); see `rentbook denylist`\n", total, len(added))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d file(s) not imported", failed, len(files))
	}
	return nil
}
