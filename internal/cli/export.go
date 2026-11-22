package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

func runExport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter to export, e.g. 2026Q3 (required)")
	outDir := fs.String("out", "", "output directory (default private/out/<quarter>)")
	force := fs.Bool("force", false, "export even if rows still need review (their Category is left blank)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	q, err := core.ParseQuarter(*quarter)
	if err != nil {
		return err
	}
	if *outDir == "" {
		*outDir = filepath.Join("private", "out", q.String())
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
		return fmt.Errorf("%d row(s) in %s still need review; run `rentbook review --quarter %s` (or pass --force)", len(open), q, q)
	}
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		return err
	}
	for _, p := range c.cfg.Properties {
		rows := report.Ledger(c.cfg, txns, q, p.Code)
		base := filepath.Join(*outDir, fmt.Sprintf("%s-%s", p.Code, q))
		var lb, tb bytes.Buffer
		if err := sheet.WriteLedger(&lb, rows); err != nil {
			return err
		}
		totals := report.Totals(rows)
		if err := sheet.WriteTotals(&tb, totals); err != nil {
			return err
		}
		if err := os.WriteFile(base+".ledger.csv", lb.Bytes(), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(base+".totals.csv", tb.Bytes(), 0o600); err != nil {
			return err
		}
		var net core.Money
		for _, v := range totals {
			net += v
		}
		label := ""
		if p.Scope == "partial" {
			label = fmt.Sprintf(" (partial: %s)", p.ScopeLabel)
		}
		fmt.Fprintf(stdout, "%s%s: %d rows, P&L net %s -> %s.ledger.csv\n", p.Code, label, len(rows), net.SheetString(), base)
	}
	fmt.Fprintf(stdout, "paste each ledger at cell B5 of its %s tab (rows only, no header)\n", q)

	// Late items: posted this quarter, but belonging to an earlier closed quarter.
	closedAt, err := c.st.ClosedQuarters(ctx)
	if err != nil {
		return err
	}
	closed := map[string]bool{}
	for k := range closedAt {
		closed[k] = true
	}
	if late := report.LateItems(txns, q, closed); len(late) > 0 {
		var lb bytes.Buffer
		lw := csv.NewWriter(&lb)
		_ = lw.Write([]string{"belongs_to", "property", "date", "description", "amount", "category", "source"})
		for _, t := range late {
			bq, _ := core.QuarterOf(t.Period)
			acct, _ := c.cfg.Account(t.AccountID)
			_ = lw.Write([]string{bq.String(), t.Property, t.Date.Format(sheet.DateLayout), t.DescriptionRaw, t.Amount.SheetString(), string(t.Category), acct.SourceLabel})
		}
		lw.Flush()
		if err := os.WriteFile(filepath.Join(*outDir, "late-items.csv"), lb.Bytes(), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%d late item(s) belong to closed quarter(s); patch those tabs (see late-items.csv)\n", len(late))
	}
	return nil
}
