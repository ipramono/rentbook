// Package report builds per-property ledgers and totals (SPEC.md §8).
package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// LedgerRow is one line of a property's quarterly ledger, in sheet terms.
type LedgerRow struct {
	Key         string
	AccountID   string
	Date        time.Time
	Description string
	Amount      core.Money
	Ignore      bool
	Notes       string
	Source      string
	Category    core.Category
	Generated   bool // a mirror line in the paying property's ledger (SPEC.md §6.3)
}

// InQuarter returns the transactions whose accounting period is in q.
func InQuarter(txns []core.Transaction, q core.Quarter) []core.Transaction {
	var out []core.Transaction
	for _, t := range txns {
		if q.Contains(t.Period) {
			out = append(out, t)
		}
	}
	return out
}

// Unresolved returns transactions in q that still need review.
func Unresolved(txns []core.Transaction, q core.Quarter) []core.Transaction {
	var out []core.Transaction
	for _, t := range InQuarter(txns, q) {
		if t.NeedsReview() {
			out = append(out, t)
		}
	}
	return out
}

// Ledger returns property's rows for quarter q, sorted by date, account, amount.
func Ledger(cfg *config.Config, txns []core.Transaction, q core.Quarter, property string) []LedgerRow {
	var rows []LedgerRow
	for _, t := range InQuarter(txns, q) {
		acct, _ := cfg.Account(t.AccountID)
		if t.Property == property {
			rows = append(rows, LedgerRow{
				Key: t.Key, AccountID: t.AccountID, Date: t.Date, Description: t.DescriptionRaw, Amount: t.Amount,
				Ignore: t.Category.Ignored(), Notes: Notes(cfg, t), Source: acct.SourceLabel, Category: t.Category,
			})
			continue
		}
		// Mirror line: this property's checking account paid (or received)
		// another property's item, so its own ledger still shows the money
		// moving, as Due To/From and ignored in totals.
		if acct.Type == "checking" && acct.DefaultProperty == property && t.Property != "" &&
			t.Category != core.Payment && t.Category != core.Transfer {
			rows = append(rows, LedgerRow{
				Key: t.Key, AccountID: t.AccountID, Date: t.Date, Description: t.DescriptionRaw, Amount: t.Amount,
				Ignore: true, Notes: fmt.Sprintf("For %s: %s", t.Property, t.Category), Source: acct.SourceLabel,
				Category: core.DueToFrom, Generated: true,
			})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		if a.Amount != b.Amount {
			return a.Amount < b.Amount
		}
		return a.Key < b.Key
	})
	return rows
}

// Notes builds the sheet's Notes cell (SPEC.md §8.2): period override, then
// cross-property link, then the owner's note, joined with "; ".
func Notes(cfg *config.Config, t core.Transaction) string {
	var parts []string
	if posted := t.Date.Format(core.PeriodLayout); t.Period != "" && t.Period != posted {
		if p, err := time.Parse(core.PeriodLayout, t.Period); err == nil {
			parts = append(parts, "For "+p.Format("Jan 2006")+" (posted "+t.Date.Format("01/02/2006")+")")
		}
	}
	acct, _ := cfg.Account(t.AccountID)
	if t.Property != "" && t.Property != acct.DefaultProperty {
		owner := acct.DefaultProperty
		switch acct.Type {
		case "checking":
			parts = append(parts, "Paid by "+owner+" ("+acct.SourceLabel+")")
		case "card":
			// A shared card's designated payers are expected; anything else is cross-property.
			if _, designated := acct.Payers[t.Property]; !designated {
				parts = append(parts, "Charged on "+acct.SourceLabel+" ("+owner+")")
			}
		}
	}
	if n := strings.TrimSpace(t.Note); n != "" {
		parts = append(parts, n)
	}
	return strings.Join(parts, "; ")
}

// Totals sums P&L categories for the given rows. Every P&L category is
// present, zero when unused; ignored (non-P&L) rows never count.
func Totals(rows []LedgerRow) map[core.Category]core.Money {
	out := make(map[core.Category]core.Money, len(core.PnLCategories))
	for _, c := range core.PnLCategories {
		out[c] = 0
	}
	for _, r := range rows {
		if r.Category.IsPnL() {
			out[r.Category] += r.Amount
		}
	}
	return out
}
