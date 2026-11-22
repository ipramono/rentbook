// Package sheet writes rentbook output in the owner's Google Sheet formats
// (SPEC.md §8.1): MM/DD/YYYY dates, -$1,234.56 amounts, TRUE/FALSE flags.
package sheet

import (
	"encoding/csv"
	"io"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
)

// LedgerColumns are the sheet's ledger columns, in order (B..H on a tab).
var LedgerColumns = []string{"Date", "Description", "Amount", "Ignore", "Notes", "Source", "Category"}

// DateLayout is the sheet's date format.
const DateLayout = "01/02/2006"

// WriteLedger writes paste-ready rows: no header, no preamble, no totals.
func WriteLedger(w io.Writer, rows []report.LedgerRow) error {
	cw := csv.NewWriter(w)
	for _, r := range rows {
		ignore := "FALSE"
		if r.Ignore {
			ignore = "TRUE"
		}
		if err := cw.Write([]string{
			r.Date.Format(DateLayout), r.Description, r.Amount.SheetString(), ignore, r.Notes, r.Source, string(r.Category),
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteTotals writes "Category,Total" for every P&L category in sheet order.
func WriteTotals(w io.Writer, totals map[core.Category]core.Money) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"Category", "Total"}); err != nil {
		return err
	}
	for _, c := range core.PnLCategories {
		if err := cw.Write([]string{string(c), totals[c].SheetString()}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteAnnual writes property, category, Q1..Q4 and Total, every P&L category
// for every property plus a net row per property. Partial-scope properties
// carry their label.
func WriteAnnual(w io.Writer, cfg *config.Config, a report.Annual) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Property", "Category", "Q1", "Q2", "Q3", "Q4", "Total"})
	for _, p := range cfg.Properties {
		name := p.Code
		if p.Scope == "partial" {
			name += " (partial: " + p.ScopeLabel + ")"
		}
		qs := a.Totals[p.Code]
		var net [4]core.Money
		for _, c := range core.PnLCategories {
			row := []string{name, string(c)}
			var total core.Money
			for i := range qs {
				v := qs[i][c]
				net[i] += v
				total += v
				row = append(row, v.SheetString())
			}
			row = append(row, total.SheetString())
			if err := cw.Write(row); err != nil {
				return err
			}
		}
		row := []string{name, "Net"}
		var total core.Money
		for i := range net {
			total += net[i]
			row = append(row, net[i].SheetString())
		}
		if err := cw.Write(append(row, total.SheetString())); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
