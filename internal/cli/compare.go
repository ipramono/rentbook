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
	"sort"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

func runCompare(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter to compare, e.g. 2026Q3 (required)")
	sheetDir := fs.String("sheet", "", "directory with the tabs as <CODE>.csv (default private/sheet/<quarter>)")
	outDir := fs.String("out", "", "report directory (default private/backtest/<quarter>)")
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
	if *outDir == "" {
		*outDir = filepath.Join("private", "backtest", q.String())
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
	var sheetRows []sheet.Row
	for _, p := range c.cfg.Properties {
		tool[p.Code] = report.Ledger(c.cfg, txns, q, p.Code)
		path := filepath.Join(*sheetDir, p.Code+".csv")
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("sheet tab for %s: %w (download the %sQ%d tab as CSV to %s)", p.Code, err, p.Code, q.Q, path)
		}
		rows, err := sheet.ParseTab(bytes.NewReader(data), p.Code, filepath.Base(path))
		if err != nil {
			return err
		}
		sheetRows = append(sheetRows, rows...)
	}
	res := sheet.Compare(tool, sheetRows)

	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		return err
	}
	exPath := filepath.Join(*outDir, "explanations.yaml")
	ex := map[string]sheet.Explanation{}
	if f, err := os.Open(exPath); err == nil {
		ex, err = sheet.LoadExplanations(f)
		_ = f.Close()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var md, cs bytes.Buffer
	if err := sheet.WriteCompareMarkdown(&md, q.String(), res, ex); err != nil {
		return err
	}
	if err := sheet.WriteCompareCSV(&cs, res, ex); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*outDir, "compare.md"), md.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*outDir, "compare.csv"), cs.Bytes(), 0o600); err != nil {
		return err
	}

	counts := map[string]int{}
	for _, d := range res.Diffs {
		counts[d.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	fmt.Fprintf(stdout, "%s: %d sheet rows, %d matched", q, len(sheetRows), res.Matched)
	if res.Generated > 0 {
		fmt.Fprintf(stdout, " (%d generated mirror line(s) set aside)", res.Generated)
	}
	fmt.Fprintln(stdout)
	for _, k := range kinds {
		info := ""
		if sheet.Informational(k) {
			info = " (info)"
		}
		fmt.Fprintf(stdout, "  %-14s %d%s\n", k, counts[k], info)
	}
	unexpl, bugs := sheet.Unexplained(res, ex)
	fmt.Fprintf(stdout, "unexplained: %d, open tool bugs: %d -> %s\n", unexpl, bugs, filepath.Join(*outDir, "compare.md"))
	return nil
}
