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
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

func runReconcile(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath, rulesPath, dbPath := commonFlags(fs)
	quarter := fs.String("quarter", "", "quarter to report, e.g. 2026Q3 (required)")
	outDir := fs.String("out", "", "where to write due-to-from.csv and unreconciled.csv (default private/out/<quarter>)")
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
	explained, err := c.st.Explanations(ctx)
	if err != nil {
		return err
	}
	explainedKeys := map[string]bool{}
	for k := range explained {
		explainedKeys[k] = true
	}
	rep := reconcile.Report(c.cfg, txns, q, time.Now(), explainedKeys)
	start, end := rep.Start, rep.End
	label := func(id string) string { a, _ := c.cfg.Account(id); return a.SourceLabel }
	line := func(t core.Transaction) string {
		s := fmt.Sprintf("%s  %-11s %12s  %s", t.Date.Format("01/02/2006"), label(t.AccountID), t.Amount.SheetString(), short(t.DescriptionRaw, 60))
		if e, ok := explained[t.Key]; ok {
			s += "  [explained: " + short(e.Note, 50) + "]"
		}
		return s
	}
	nonDesignated := rep.NonDesignated
	fmt.Fprintf(stdout, "%s card payments: %d matched to a checking payment\n", q, rep.Matched)
	if rep.Reversed > 0 {
		fmt.Fprintf(stdout, "%s payments cancelled or returned (set aside, net zero): %d\n", q, rep.Reversed)
	}
	section := func(title string, ts []core.Transaction) {
		fmt.Fprintf(stdout, "\n%s: %d\n", title, len(ts))
		for _, t := range ts {
			fmt.Fprintln(stdout, "  "+line(t))
		}
	}
	fmt.Fprintf(stdout, "\npaid from an account not set up to pay that card: %d\n", len(nonDesignated))
	for _, m := range nonDesignated {
		fmt.Fprintf(stdout, "  %s\n    paid by %s on %s\n", line(m.Card), label(m.Checking.AccountID), m.Checking.Date.Format("01/02/2006"))
	}
	section("card payments with no matching checking payment", rep.UnmatchedCard)
	section("checking payments with no matching card payment", rep.UnmatchedChecking)
	fmt.Fprintf(stdout, "\nwho owes whom (%s):\n", q)
	for _, pr := range rep.Pairs {
		fmt.Fprintf(stdout, "  %s / %s: opening %s, closing %s\n", pr.A, pr.B, reconcile.Owes(pr.A, pr.B, pr.Opening), reconcile.Owes(pr.A, pr.B, pr.Closing))
		for _, e := range pr.Entries {
			nd := ""
			if e.NotDebt {
				nd = "  [not a debt: explained]"
			}
			fmt.Fprintf(stdout, "    %s  %-10s %s owes %s %s  (%s)%s\n", e.Date.Format("01/02/2006"), e.Kind, e.OwedBy, e.OwedTo, e.Amount.SheetString(), e.Note, nd)
		}
	}
	if len(rep.Pairs) == 0 {
		fmt.Fprintln(stdout, "  nothing owed between properties")
	}
	fmt.Fprintf(stdout, "\nunpaid card shares as of %s:\n", end.Format("01/02/2006"))
	if len(rep.Unpaid) == 0 {
		fmt.Fprintln(stdout, "  none")
	}
	if rep.PaidSince > 0 {
		fmt.Fprintf(stdout, "  (%d unpaid at quarter end, paid since)\n", rep.PaidSince)
	}
	for _, u := range rep.Unpaid {
		stale := ""
		if u.Stale {
			stale = fmt.Sprintf("  <- older than %d days: payment missing?", reconcile.StaleUnpaidDays)
		}
		fmt.Fprintf(stdout, "  %-11s %s: %s unpaid since %s%s\n", label(u.AccountID), u.Property, u.Amount.SheetString(), u.Oldest.Format("01/02/2006"), stale)
	}
	unpaired := rep.UnpairedTransfers
	section("transfers with no matching other side", unpaired)
	if open := report.Unresolved(txns, q); len(open) > 0 {
		fmt.Fprintf(stdout, "\nnote: %d row(s) still need review; categories may change matching\n", len(open))
	}
	led := reconcile.DueToFrom(c.cfg, txns, end)
	led.SetAside(explainedKeys)

	// CSVs for the record.
	if *outDir == "" {
		*outDir = filepath.Join("private", "out", q.String())
	}
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		return err
	}
	var due, unrec bytes.Buffer
	dw := csv.NewWriter(&due)
	_ = dw.Write([]string{"date", "kind", "owed_by", "owed_to", "amount", "note"})
	for _, e := range led.Entries {
		if !e.Date.Before(start) && !e.NotDebt {
			_ = dw.Write([]string{e.Date.Format(sheet.DateLayout), e.Kind, e.OwedBy, e.OwedTo, e.Amount.SheetString(), e.Note})
		}
	}
	dw.Flush()
	uw := csv.NewWriter(&unrec)
	_ = uw.Write([]string{"issue", "date", "source", "amount", "description"})
	row := func(issue string, t core.Transaction) {
		_ = uw.Write([]string{issue, t.Date.Format(sheet.DateLayout), label(t.AccountID), t.Amount.SheetString(), t.DescriptionRaw})
	}
	for _, m := range nonDesignated {
		row("paid from non-designated account "+label(m.Checking.AccountID), m.Card)
	}
	for _, t := range rep.UnmatchedCard {
		row("card payment without checking payment", t)
	}
	for _, t := range rep.UnmatchedChecking {
		row("checking payment without card payment", t)
	}
	for _, t := range unpaired {
		row("transfer without other side", t)
	}
	for _, u := range rep.Unpaid {
		if u.Stale {
			_ = uw.Write([]string{"stale unpaid card share " + u.Property, u.Oldest.Format(sheet.DateLayout), label(u.AccountID), u.Amount.SheetString(), ""})
		}
	}
	uw.Flush()
	if err := os.WriteFile(filepath.Join(*outDir, "due-to-from.csv"), due.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*outDir, "unreconciled.csv"), unrec.Bytes(), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nwrote due-to-from.csv and unreconciled.csv to %s\n", *outDir)
	return nil
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
