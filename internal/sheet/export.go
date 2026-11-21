// Package sheet writes rentbook output in the owner's Google Sheet formats
// (SPEC.md §8.1): MM/DD/YYYY dates, -$1,234.56 amounts, TRUE/FALSE flags.
package sheet

import (
	"encoding/csv"
	"io"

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
