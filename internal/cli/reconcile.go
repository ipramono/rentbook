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
	// Match over all data (payments cross quarter ends), report the quarter.
	p := reconcile.MatchPayments(c.cfg, txns)
	inQ := func(t core.Transaction) bool { return q.Contains(t.Period) }
	label := func(id string) string { a, _ := c.cfg.Account(id); return a.SourceLabel }
	line := func(t core.Transaction) string {
		return fmt.Sprintf("%s  %-11s %12s  %s", t.Date.Format("01/02/2006"), label(t.AccountID), t.Amount.SheetString(), short(t.DescriptionRaw, 60))
	}

	matched := 0
	var nonDesignated []reconcile.Match
	for _, m := range p.Matches {
		if inQ(m.Card) {
			matched++
			if !m.Designated {
				nonDesignated = append(nonDesignated, m)
			}
		}
	}
	fmt.Fprintf(stdout, "%s card payments: %d matched to a checking payment\n", q, matched)
	section := func(title string, ts []core.Transaction) {
		var rows []string
		for _, t := range ts {
			if inQ(t) {
				rows = append(rows, "  "+line(t))
			}
		}
		fmt.Fprintf(stdout, "\n%s: %d\n", title, len(rows))
		for _, r := range rows {
			fmt.Fprintln(stdout, r)
		}
	}
	fmt.Fprintf(stdout, "\npaid from an account not set up to pay that card: %d\n", len(nonDesignated))
	for _, m := range nonDesignated {
		fmt.Fprintf(stdout, "  %s\n    paid by %s on %s\n", line(m.Card), label(m.Checking.AccountID), m.Checking.Date.Format("01/02/2006"))
	}
	section("card payments with no matching checking payment", p.UnmatchedCard)
	section("checking payments with no matching card payment", p.UnmatchedChecking)
	// Who owes whom.
	start := time.Date(q.Year, time.Month(q.Q*3-2), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 3, -1)
	led := reconcile.DueToFrom(c.cfg, txns, end)
	var codes []string
	for _, p := range c.cfg.Properties {
		codes = append(codes, p.Code)
	}
	fmt.Fprintf(stdout, "\nwho owes whom (%s):\n", q)
	anyPair := false
	for i, a := range codes {
		for _, b := range codes[i+1:] {
			opening := led.Balance(a, b, start.AddDate(0, 0, -1))
			closing := led.Balance(a, b, end)
			var items []reconcile.Entry
			for _, e := range led.Entries {
				if !e.Date.Before(start) && ((e.OwedBy == a && e.OwedTo == b) || (e.OwedBy == b && e.OwedTo == a)) {
					items = append(items, e)
				}
			}
			if opening == 0 && closing == 0 && len(items) == 0 {
				continue
			}
			anyPair = true
			fmt.Fprintf(stdout, "  %s / %s: opening %s, closing %s\n", a, b, owes(a, b, opening), owes(a, b, closing))
			for _, e := range items {
				fmt.Fprintf(stdout, "    %s  %-10s %s owes %s %s  (%s)\n", e.Date.Format("01/02/2006"), e.Kind, e.OwedBy, e.OwedTo, e.Amount.SheetString(), e.Note)
			}
		}
	}
	if !anyPair {
		fmt.Fprintln(stdout, "  nothing owed between properties")
	}
	fmt.Fprintf(stdout, "\nunpaid card shares as of %s:\n", end.Format("01/02/2006"))
	if len(led.Unpaid) == 0 {
		fmt.Fprintln(stdout, "  none")
	}
	for _, u := range led.Unpaid {
		stale := ""
		if u.Stale {
			stale = fmt.Sprintf("  <- older than %d days: payment missing?", reconcile.StaleUnpaidDays)
		}
		fmt.Fprintf(stdout, "  %-11s %s: %s unpaid since %s%s\n", label(u.AccountID), u.Property, u.Amount.SheetString(), u.Oldest.Format("01/02/2006"), stale)
	}
	var unpaired []core.Transaction
	for _, t := range led.UnpairedTransfers {
		if inQ(t) {
			unpaired = append(unpaired, t)
		}
	}
	section("transfers with no matching other side", unpaired)
	if open := report.Unresolved(txns, q); len(open) > 0 {
		fmt.Fprintf(stdout, "\nnote: %d row(s) still need review; categories may change matching\n", len(open))
	}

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
		if !e.Date.Before(start) {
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
	for _, t := range p.UnmatchedCard {
		if inQ(t) {
			row("card payment without checking payment", t)
		}
	}
	for _, t := range p.UnmatchedChecking {
		if inQ(t) {
			row("checking payment without card payment", t)
		}
	}
	for _, t := range unpaired {
		row("transfer without other side", t)
	}
	for _, u := range led.Unpaid {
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

// owes renders a balance of "a owes b" (negative: b owes a).
func owes(a, b string, n core.Money) string {
	switch {
	case n > 0:
		return fmt.Sprintf("%s owes %s %s", a, b, n.SheetString())
	case n < 0:
		return fmt.Sprintf("%s owes %s %s", b, a, (-n).SheetString())
	}
	return "settled"
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
