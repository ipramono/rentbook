package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

// unreconciledCount counts items in q that reconciliation could not explain.
func unreconciledCount(c *common, txns []core.Transaction, q core.Quarter) int {
	ex, err := c.st.Explanations(context.Background())
	if err != nil {
		return 0
	}
	explained := map[string]bool{}
	for k := range ex {
		explained[k] = true
	}
	return reconcile.IssueCount(c.cfg, txns, q, time.Now(), explained)
}

func runClose(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter to close, e.g. 2026Q4 (required)")
	force := fs.Bool("force", false, "close even if rows still need review")
	if err := fs.Parse(args); err != nil {
		return err
	}
	q, err := core.ParseQuarter(*quarter)
	if err != nil {
		return err
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	txns, err := c.st.Transactions(ctx, store.Filter{})
	if err != nil {
		return err
	}
	if open := report.Unresolved(txns, q); len(open) > 0 && !*force {
		return fmt.Errorf("%d row(s) in %s still need review; run `rentbook review --quarter %s` first (or pass --force)", len(open), q, q)
	}
	if n := unreconciledCount(c, txns, q); n > 0 {
		fmt.Fprintf(stdout, "warning: %d unreconciled item(s) in %s; see `rentbook reconcile --quarter %s`\n", n, q, q)
	}
	closed, err := c.st.ClosedQuarters(ctx)
	if err != nil {
		return err
	}
	if at, ok := closed[q.String()]; ok {
		fmt.Fprintf(stdout, "%s was already closed on %s\n", q, at.Format("01/02/2006"))
		return nil
	}
	if err := c.st.CloseQuarter(ctx, q, time.Now()); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "closed %s. Rows that later turn out to belong to it are listed as late items in the next quarter's export.\n", q)
	return nil
}

func runReport(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "annual" {
		return errors.New("usage: rentbook report annual --year YYYY [--out DIR]")
	}
	fs := flag.NewFlagSet("report annual", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	year := fs.Int("year", 0, "year, e.g. 2026 (required)")
	outDir := fs.String("out", "", "output directory (default private/out)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *year < 2000 || *year > 2100 {
		return errors.New("report annual: --year is required (e.g. --year 2026)")
	}
	if *outDir == "" {
		*outDir = filepath.Join("private", "out")
	}
	ctx := context.Background()
	c, err := openCommon(ctx, *cfgPath, *rulesPath, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = c.st.Close() }()
	txns, err := c.st.Transactions(ctx, store.Filter{})
	if err != nil {
		return err
	}
	a := report.BuildAnnual(c.cfg, txns, *year)
	var b bytes.Buffer
	if err := sheet.WriteAnnual(&b, c.cfg, a); err != nil {
		return err
	}
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(*outDir, fmt.Sprintf("annual-%d.csv", *year))
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		return err
	}
	for i, n := range a.NeedsReview {
		if n > 0 {
			fmt.Fprintf(stdout, "warning: %dQ%d has %d row(s) still needing review; its totals may change\n", *year, i+1, n)
		}
	}
	fmt.Fprintf(stdout, "wrote %s\n", path)
	return nil
}
