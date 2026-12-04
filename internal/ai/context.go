package ai

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/sheet"
)

// Similar is a redacted past transaction shown to Claude as precedent.
type Similar struct {
	Description string `json:"description"` // redacted
	Direction   string `json:"direction"`
	Amount      string `json:"amount_range"`
	Account     string `json:"account_type"`
	Category    string `json:"category"`
	Property    string `json:"property"`
	Month       string `json:"month"`
	DecidedBy   string `json:"decided_by"`
}

// Masker replaces private text (deny-listed terms) in bank-derived text. A
// nil Masker leaves text unchanged.
type Masker func(string) string

func (m Masker) apply(s string) string {
	if m == nil {
		return s
	}
	return m(s)
}

func similarOf(cfg *config.Config, t core.Transaction, mask Masker) Similar {
	r := BuildRequest(cfg, t)
	return Similar{Description: mask.apply(r.Description), Direction: r.Direction, Amount: r.AmountBucket, Account: r.AccountType,
		Category: string(t.Category), Property: t.Property, Month: t.Period, DecidedBy: chosenBy(t.CategorySource)}
}

// FindSimilar returns up to n categorized transactions most like t, by the
// words their descriptions share (owner decisions first among equals).
func FindSimilar(cfg *config.Config, t core.Transaction, all []core.Transaction, n int, mask Masker) []Similar {
	type scored struct {
		t     core.Transaction
		score float64
	}
	var cands []scored
	for _, x := range all {
		if x.Key == t.Key || x.Category == "" || x.NeedsReview() {
			continue
		}
		if s := sheet.Similarity(t.DescriptionNorm, x.DescriptionNorm); s > 0 {
			if x.AccountID == t.AccountID {
				s += 0.05 // same account is a slightly better precedent
			}
			cands = append(cands, scored{x, s})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		di, dj := cands[i].t.CategorySource == "decision", cands[j].t.CategorySource == "decision"
		if di != dj {
			return di
		}
		return cands[i].t.Date.After(cands[j].t.Date)
	})
	out := []Similar{}
	for i := 0; i < len(cands) && i < n; i++ {
		out = append(out, similarOf(cfg, cands[i].t, mask))
	}
	return out
}

// conventions explains the books' categories and practices. It is public
// (it restates SPEC.md), so it carries no private data.
const conventions = `## Conventions in these books

- Categories counted in profit and loss: Admin, Capital Expenditure, Cleaning and Janitorial Services, Income, Insurance, Landscaping, Management, Marketing & Advertising, Meals Expense, Mortgage Payment, Operating Supply, Property Tax, Repair & Maintenance, Utility.
- Not counted (kept for reconciliation, marked Ignore): **Payment** (a card payment, on both the card and the checking side), **Transfer** (money between the partnership's own accounts), **Security Deposit** (a tenant's deposit received or refunded: money held, not income or expense; any part kept is Income), **Due To/From Other Properties** (never assigned directly; derived when one property's account pays another's item).
- Every transaction belongs to exactly one property (a code like SP). An account has a default property; rules can override it, e.g. one vendor billing two properties on a shared card, told apart by the invoice amount.
- When one property's account pays another property's expense, the expense stays with the property it belongs to; the tool tracks who owes whom separately.
- A transaction can be booked to a different month than it posted (e.g. a January payment for December).
- Mortgage payments are one amount (no interest/principal split).`

// BuildContext writes the redacted "context pack" for a Claude Project: the
// conventions, property profiles, the owner's notes, and every transaction
// (redacted, deny-listed terms masked) with how it was categorized. The
// owner's notes are not masked: callers check the result and refuse.
func BuildContext(cfg *config.Config, txns []core.Transaction, notes string, now time.Time, mask Masker) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Bookkeeping context for a rental partnership\n\n")
	fmt.Fprintf(&b, "Generated %s by the owner's bookkeeping tool, to upload as knowledge in a Claude Project. ", now.Format("2006-01-02"))
	b.WriteString("Use it to answer questions about how to categorize transactions, consistently with the owner's past practice. ")
	b.WriteString("Everything is redacted: personal names, account numbers and reference codes are replaced by placeholders such as <PERSON>, <NAME>, <NUM>, <REF>, <ID>, and amounts are ranges. Don't try to recover what the placeholders hide.\n\n")
	if start, ok := cfg.Start(); ok {
		fmt.Fprintf(&b, "The books start on %s.\n\n", start.Format("2006-01-02"))
	}
	b.WriteString(conventions + "\n\n")

	b.WriteString("## Properties\n\n")
	for _, p := range cfg.Properties {
		var own []string
		for _, a := range cfg.Accounts {
			if a.DefaultProperty == p.Code {
				own = append(own, a.Type)
			}
		}
		var shared []string
		for _, a := range cfg.Accounts {
			if _, pays := a.Payers[p.Code]; pays && a.DefaultProperty != p.Code {
				shared = append(shared, "a shared "+a.Type+" (with "+a.DefaultProperty+")")
			}
		}
		line := fmt.Sprintf("- **%s**: accounts: %s", p.Code, strings.Join(own, ", "))
		if len(shared) > 0 {
			line += "; also " + strings.Join(shared, ", ")
		}
		if p.Scope == "partial" {
			line += ". Only partly kept in these books: a property manager keeps the main books"
		}
		b.WriteString(line + ".\n")
	}
	b.WriteString("\n")

	if n := strings.TrimSpace(notes); n != "" {
		b.WriteString("## The owner's notes\n\n" + n + "\n\n")
	}

	b.WriteString("## Transactions (redacted)\n\n")
	b.WriteString("month | direction | amount range | account | description | category | property | decided by\n")
	b.WriteString("--- | --- | --- | --- | --- | --- | --- | ---\n")
	sorted := append([]core.Transaction{}, txns...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Date.Before(sorted[j].Date) })
	for _, t := range sorted {
		s := similarOf(cfg, t, mask)
		cat := s.Category
		if t.NeedsReview() {
			cat = "(not decided yet)"
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s | %s | %s | %s | %s\n", s.Month, s.Direction, s.Amount, s.Account,
			strings.ReplaceAll(s.Description, "|", "/"), cat, s.Property, s.DecidedBy)
	}
	return b.String()
}
