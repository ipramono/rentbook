package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

// runAdoptSheet takes owner decisions from a hand-made quarter in the sheet
// (downloaded tabs, as for compare). Preview by default; --yes saves.
func runAdoptSheet(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("adopt-sheet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter, e.g. 2026Q1 (required)")
	sheetDir := fs.String("sheet", "", "directory with the tabs as <CODE>.csv (default private/sheet/<quarter>)")
	yes := fs.Bool("yes", false, "save the planned decisions (default: preview only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	q, err := core.ParseQuarter(*quarter)
	if err != nil {
		return err
	}
	if *sheetDir == "" {
		*sheetDir = filepath.Join("private", "sheet", q.String())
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
	tool := map[string][]report.LedgerRow{}
	var rows []sheet.Row
	props := map[string]bool{}
	for _, p := range c.cfg.Properties {
		props[p.Code] = true
		tool[p.Code] = report.Ledger(c.cfg, txns, q, p.Code)
		path := filepath.Join(*sheetDir, p.Code+".csv")
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("sheet tab for %s: %w (download the %sQ%d tab as CSV to %s)", p.Code, err, p.Code, q.Q, path)
		}
		r, err := sheet.ParseTab(bytes.NewReader(data), p.Code, filepath.Base(path))
		if err != nil {
			return err
		}
		rows = append(rows, r...)
	}
	res := sheet.Compare(tool, rows)
	byKey := map[string]core.Transaction{}
	for _, t := range txns {
		byKey[t.Key] = t
	}
	plan := sheet.Adoptions(res, byKey, props)

	groups := []struct{ kind, title string }{
		{sheet.AdoptReview, "waiting for review: take the sheet's answer"},
		{sheet.AdoptDiffers, "rules decided otherwise: the sheet wins"},
		{sheet.SkipDecided, "you already decided these in rentbook: kept as you decided"},
		{sheet.SkipCategory, "sheet category can't be assigned (e.g. Due To/From): left alone"},
		{sheet.SkipAmount, "amounts differ between sheet and bank: left alone, check these"},
		{sheet.SkipNoCategory, "sheet row has no category: left alone"},
		{sheet.SkipProperty, "unknown tab: left alone"},
	}
	count := map[string]int{}
	for _, a := range plan {
		count[a.Kind]++
	}
	fmt.Fprintf(stdout, "%s: %d sheet rows, %d matched to transactions; %d already agree\n", q, len(rows), len(res.Pairs), count[sheet.AdoptSame])
	for _, g := range groups {
		if count[g.kind] == 0 {
			continue
		}
		fmt.Fprintf(stdout, "\n%s (%d):\n", g.title, count[g.kind])
		for _, a := range plan {
			if a.Kind == g.kind {
				fmt.Fprintf(stdout, "  %s:%d  %s  %s  %s\n    rentbook: %s  ->  sheet: %s · %s%s\n", a.Sheet.Property, a.Sheet.Line,
					a.Sheet.Date.Format("01/02/2006"), a.Sheet.Amount.SheetString(), short(a.Sheet.Description, 50),
					a.Before, a.Category, a.Property, noteSuffix(a.Note))
			}
		}
	}
	only := 0
	for _, d := range res.Diffs {
		if d.Kind == sheet.OnlyInSheet || d.Kind == sheet.OnlyInTool {
			only++
		}
	}
	if only > 0 {
		fmt.Fprintf(stdout, "\n%d row(s) are only in the sheet or only in rentbook; see `rentbook compare --quarter %s`\n", only, q)
	}
	toSave := count[sheet.AdoptReview] + count[sheet.AdoptDiffers]
	if !*yes {
		fmt.Fprintf(stdout, "\npreview only: %d decision(s) would be saved; run again with --yes to save them\n", toSave)
		return nil
	}
	now := time.Now()
	for _, a := range plan {
		if a.Kind != sheet.AdoptReview && a.Kind != sheet.AdoptDiffers {
			continue
		}
		note := a.Note
		if note == "" {
			note = "from the sheet"
		}
		if err := c.st.SaveDecision(ctx, core.Decision{Key: a.Key, Category: a.Category, Property: a.Property, Note: note, DecidedAt: now}); err != nil {
			return err
		}
	}
	sum, err := categorize.Run(ctx, c.cfg, c.rules, c.st)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nsaved %d decision(s) from the sheet; %s\n", toSave, sum)
	return nil
}

func noteSuffix(n string) string {
	if n == "" {
		return ""
	}
	return "  (note: " + short(n, 40) + ")"
}
