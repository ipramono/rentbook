package reconcile

import (
	"fmt"
	"sort"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Entry kinds.
const (
	KindPaidFor   = "paid_for"   // one property's checking paid (or received) another's item
	KindCardShare = "card_share" // a card payment covered another property's charges
	KindTransfer  = "transfer"   // money moved between two properties' checking accounts
)

// StaleUnpaidDays flags card charges still unpaid this long after they posted.
const StaleUnpaidDays = 60

// Entry is "OwedBy owes OwedTo Amount", with the transactions behind it.
type Entry struct {
	Date           time.Time
	Kind           string
	OwedBy, OwedTo string
	Amount         core.Money // positive
	Keys           []string   // transactions that created the entry
	Note           string
	// Card shares: the dates of the charges the payment covered (the entry
	// itself is dated on the payment).
	ChargesFrom, ChargesTo time.Time
	// NotDebt: the owner marked this transfer as not a debt between the
	// properties (e.g. a reused account swept of a sold property's cash).
	// It stays listed but counts toward no balance.
	NotDebt bool
}

// Unpaid is a property's share of a card still not paid as of a date.
type Unpaid struct {
	AccountID string
	Property  string
	Amount    core.Money // positive
	Oldest    time.Time
	Stale     bool
}

// Ledger is the cross-property position as of a date.
type Ledger struct {
	AsOf              time.Time
	Entries           []Entry
	Unpaid            []Unpaid
	UnpairedTransfers []core.Transaction
}

// Balance returns how much a owes b in total (negative: b owes a), over
// entries dated on or before t.
func (l Ledger) Balance(a, b string, through time.Time) core.Money {
	var n core.Money
	for _, e := range l.Entries {
		if e.NotDebt || e.Date.After(through) {
			continue
		}
		switch {
		case e.OwedBy == a && e.OwedTo == b:
			n += e.Amount
		case e.OwedBy == b && e.OwedTo == a:
			n -= e.Amount
		}
	}
	return n
}

// SetAside marks transfer entries whose rows the owner explained as not a
// debt. Only transfers: card shares follow from payments and charges, and a
// wrong one is fixed by fixing those rows.
func (l *Ledger) SetAside(explained map[string]bool) {
	for i, e := range l.Entries {
		if e.Kind != KindTransfer {
			continue
		}
		for _, k := range e.Keys {
			if explained[k] {
				l.Entries[i].NotDebt = true
			}
		}
	}
}

// DueToFrom derives the cross-property ledger from categorized transactions
// dated on or before asOf (SPEC.md §6.2). Card payments take their payer
// from payment matching (Transaction.Property after categorize).
func DueToFrom(cfg *config.Config, txns []core.Transaction, asOf time.Time) Ledger {
	l := Ledger{AsOf: asOf}
	acct := map[string]config.Account{}
	for _, a := range cfg.Accounts {
		acct[a.ID] = a
	}
	var in []core.Transaction
	for _, t := range txns {
		if !t.Date.After(asOf) {
			in = append(in, t)
		}
	}
	sort.SliceStable(in, func(i, j int) bool {
		if !in[i].Date.Equal(in[j].Date) {
			return in[i].Date.Before(in[j].Date)
		}
		return in[i].Key < in[j].Key
	})

	// 1. Checking accounts paying (or receiving) another property's items.
	for _, t := range in {
		a := acct[t.AccountID]
		if a.Type != "checking" || t.Property == "" || t.Property == a.DefaultProperty ||
			t.Category == core.Payment || t.Category == core.Transfer {
			continue
		}
		e := Entry{Date: t.Date, Kind: KindPaidFor, Keys: []string{t.Key}}
		if t.Amount < 0 {
			e.OwedBy, e.OwedTo, e.Amount = t.Property, a.DefaultProperty, -t.Amount
			e.Note = fmt.Sprintf("%s paid %s's %s", a.SourceLabel, t.Property, t.Category)
		} else {
			e.OwedBy, e.OwedTo, e.Amount = a.DefaultProperty, t.Property, t.Amount
			e.Note = fmt.Sprintf("%s received %s's %s", a.SourceLabel, t.Property, t.Category)
		}
		l.Entries = append(l.Entries, e)
	}

	// 2. Card shares, replayed per card in date order.
	type charge struct {
		key       string
		date      time.Time
		remaining core.Money
	}
	for _, a := range cfg.Accounts {
		if a.Type != "card" {
			continue
		}
		unpaid := map[string][]*charge{} // property -> oldest first
		credit := map[string]core.Money{}
		for _, t := range in {
			if t.AccountID != a.ID || t.Category == core.Transfer {
				continue
			}
			p := t.Property
			switch {
			case t.Category == core.Payment && t.Amount > 0:
				// A payment pays a statement: charges from before the payment's
				// month first, then newer ones. Within each tier: the payer's own
				// charges, then a property whose oldest charges the remainder
				// exactly adds up to, otherwise oldest first across properties.
				left := t.Amount
				monthStart := time.Date(t.Date.Year(), t.Date.Month(), 1, 0, 0, 0, 0, time.UTC)
				covered := map[string]*Entry{}
				var order []string
				for _, older := range []bool{true, false} {
					inTier := func(c *charge) bool { return c.remaining > 0 && c.date.Before(monthStart) == older }
					for _, c := range unpaid[p] {
						if left == 0 {
							break
						}
						if inTier(c) {
							use := min(left, c.remaining)
							c.remaining -= use
							left -= use
						}
					}
					var others []*charge
					owner := map[*charge]string{}
					for q, cs := range unpaid {
						if q == p {
							continue
						}
						for _, c := range cs {
							if inTier(c) {
								others = append(others, c)
								owner[c] = q
							}
						}
					}
					sort.SliceStable(others, func(i, j int) bool {
						if !others[i].date.Equal(others[j].date) {
							return others[i].date.Before(others[j].date)
						}
						return owner[others[i]] < owner[others[j]]
					})
					running := map[string]core.Money{}
					hits := map[string]bool{}
					for _, c := range others {
						q := owner[c]
						running[q] += c.remaining
						if running[q] == left {
							hits[q] = true
						}
					}
					if len(hits) == 1 { // exactly one property fits: its statement was paid
						for q := range hits {
							sort.SliceStable(others, func(i, j int) bool { return owner[others[i]] == q && owner[others[j]] != q })
						}
					}
					for _, c := range others {
						if left == 0 {
							break
						}
						use := min(left, c.remaining)
						c.remaining -= use
						left -= use
						q := owner[c]
						e, ok := covered[q]
						if !ok {
							e = &Entry{Date: t.Date, Kind: KindCardShare, OwedBy: q, OwedTo: p, Keys: []string{t.Key},
								Note: fmt.Sprintf("%s payment covered %s's charges", a.SourceLabel, q)}
							covered[q] = e
							order = append(order, q)
						}
						e.Amount += use
						e.Keys = append(e.Keys, c.key)
						if e.ChargesFrom.IsZero() || c.date.Before(e.ChargesFrom) {
							e.ChargesFrom = c.date
						}
						if c.date.After(e.ChargesTo) {
							e.ChargesTo = c.date
						}
					}
				}
				for _, q := range order {
					l.Entries = append(l.Entries, *covered[q])
				}
				credit[p] += left
				for q := range unpaid {
					unpaid[q] = compact(unpaid[q], func(c *charge) bool { return c.remaining > 0 })
				}
			case t.Amount < 0: // a charge
				amt := -t.Amount
				use := min(amt, credit[p])
				credit[p] -= use
				if amt -= use; amt > 0 {
					unpaid[p] = append(unpaid[p], &charge{key: t.Key, date: t.Date, remaining: amt})
				}
			case t.Amount > 0: // refund or credit: reduce this property's oldest unpaid
				left := t.Amount
				for _, c := range unpaid[p] {
					use := min(left, c.remaining)
					c.remaining -= use
					left -= use
				}
				credit[p] += left
				unpaid[p] = compact(unpaid[p], func(c *charge) bool { return c.remaining > 0 })
			}
		}
		props := make([]string, 0, len(unpaid))
		for q := range unpaid {
			props = append(props, q)
		}
		sort.Strings(props)
		for _, q := range props {
			var u Unpaid
			for _, c := range unpaid[q] {
				if c.remaining <= 0 {
					continue
				}
				if u.Amount == 0 {
					u = Unpaid{AccountID: a.ID, Property: q, Oldest: c.date}
				}
				u.Amount += c.remaining
			}
			if u.Amount > 0 {
				u.Stale = asOf.Sub(u.Oldest) > StaleUnpaidDays*24*time.Hour
				l.Unpaid = append(l.Unpaid, u)
			}
		}
	}

	// 3. Transfers between two properties' checking accounts.
	var outs, ins []core.Transaction
	for _, t := range in {
		if t.Category != core.Transfer || acct[t.AccountID].Type != "checking" {
			continue
		}
		if t.Amount < 0 {
			outs = append(outs, t)
		} else {
			ins = append(ins, t)
		}
	}
	used := make([]bool, len(ins))
	for _, o := range outs {
		best := -1
		for i, n := range ins {
			if used[i] || n.Amount != -o.Amount || n.AccountID == o.AccountID || days(o.Date, n.Date) > MaxPaymentDays {
				continue
			}
			if best < 0 || days(o.Date, n.Date) < days(o.Date, ins[best].Date) {
				best = i
			}
		}
		if best < 0 {
			l.UnpairedTransfers = append(l.UnpairedTransfers, o)
			continue
		}
		used[best] = true
		from, to := acct[o.AccountID].DefaultProperty, acct[ins[best].AccountID].DefaultProperty
		if from != to {
			l.Entries = append(l.Entries, Entry{Date: o.Date, Kind: KindTransfer, OwedBy: to, OwedTo: from, Amount: -o.Amount,
				Keys: []string{o.Key, ins[best].Key}, Note: fmt.Sprintf("%s transferred to %s", from, to)})
		}
	}
	for i, n := range ins {
		if !used[i] {
			l.UnpairedTransfers = append(l.UnpairedTransfers, n)
		}
	}

	sort.SliceStable(l.Entries, func(i, j int) bool { return l.Entries[i].Date.Before(l.Entries[j].Date) })
	return l
}

func compact[T any](s []T, keep func(T) bool) []T {
	out := s[:0]
	for _, x := range s {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// IssueCount counts what reconciliation flags for quarter q and the owner
// hasn't marked as explained: payments from a non-designated account,
// unmatched payments, unpaired transfers, and stale unpaid card shares.
func IssueCount(cfg *config.Config, txns []core.Transaction, q core.Quarter, now time.Time, explained map[string]bool) int {
	return Report(cfg, txns, q, now, explained).OpenCount(explained)
}

// OpenCount counts the report's items not marked as explained (by
// transaction key). Stale card shares can't be explained: a payment
// resolves them.
func (r QuarterReport) OpenCount(explained map[string]bool) int {
	n := 0
	for _, m := range r.NonDesignated {
		if !explained[m.Card.Key] {
			n++
		}
	}
	for _, ts := range [][]core.Transaction{r.UnmatchedCard, r.UnmatchedChecking, r.UnpairedTransfers} {
		for _, t := range ts {
			if !explained[t.Key] {
				n++
			}
		}
	}
	for _, u := range r.Unpaid {
		if u.Stale {
			n++
		}
	}
	return n
}

// Pair is what one property owes another over a quarter: the balance before
// it, the entries in it, and the balance at its end (positive: A owes B).
type Pair struct {
	A, B             string
	Opening, Closing core.Money
	New              core.Money            // net of this quarter's entries
	Earlier          map[string]core.Money // the opening balance by the quarter its entries are dated in
	Entries          []Entry
}

// QuarterReport is everything reconciliation shows for one quarter.
type QuarterReport struct {
	Start, End        time.Time
	Matched           int
	Reversed          int // payments cancelled or returned on the same account, set aside
	NonDesignated     []Match
	UnmatchedCard     []core.Transaction
	UnmatchedChecking []core.Transaction
	Pairs             []Pair // only pairs with something to show
	Unpaid            []Unpaid
	// PaidSince counts card shares unpaid at the end of a finished quarter
	// that have been paid since; they're left out of Unpaid (owner decision
	// 2026-11-26: a past quarter shows only what is still unpaid today).
	PaidSince         int
	UnpairedTransfers []core.Transaction
}

// Report builds the quarter's reconciliation. Payments are matched over all
// data (they cross quarter ends); lists keep the quarter's rows. Unpaid card
// shares are aged as of the quarter's end, or as of now while it's running.
// Transfers between properties whose rows are explained are not debts.
func Report(cfg *config.Config, txns []core.Transaction, q core.Quarter, now time.Time, explained map[string]bool) QuarterReport {
	start := time.Date(q.Year, time.Month(q.Q*3-2), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 3, -1)
	r := QuarterReport{Start: start, End: end}
	inQ := func(t core.Transaction) bool { return q.Contains(t.Period) }
	keep := func(ts []core.Transaction) []core.Transaction {
		var out []core.Transaction
		for _, t := range ts {
			if inQ(t) {
				out = append(out, t)
			}
		}
		return out
	}
	p := MatchPayments(cfg, txns)
	for _, m := range p.Matches {
		if inQ(m.Card) {
			r.Matched++
			if !m.Designated {
				r.NonDesignated = append(r.NonDesignated, m)
			}
		}
	}
	for _, rv := range p.Reversals {
		if inQ(rv.Payment) {
			r.Reversed++
		}
	}
	r.UnmatchedCard, r.UnmatchedChecking = keep(p.UnmatchedCard), keep(p.UnmatchedChecking)
	led := DueToFrom(cfg, txns, end)
	led.SetAside(explained)
	r.Unpaid = led.Unpaid
	ref := end
	if today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC); today.Before(end) {
		ref = today
	}
	for i := range r.Unpaid {
		r.Unpaid[i].Stale = ref.Sub(r.Unpaid[i].Oldest) > StaleUnpaidDays*24*time.Hour
	}
	if ref.Equal(end) && len(r.Unpaid) > 0 {
		// A finished quarter: keep a share only if a charge from on or
		// before its end is still unpaid today (payments go oldest first).
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		still := map[[2]string]bool{}
		for _, u := range DueToFrom(cfg, txns, today).Unpaid {
			if !u.Oldest.After(end) {
				still[[2]string{u.AccountID, u.Property}] = true
			}
		}
		r.Unpaid = compact(r.Unpaid, func(u Unpaid) bool {
			if still[[2]string{u.AccountID, u.Property}] {
				return true
			}
			r.PaidSince++
			return false
		})
	}
	r.UnpairedTransfers = keep(led.UnpairedTransfers)
	var codes []string
	for _, pr := range cfg.Properties {
		codes = append(codes, pr.Code)
	}
	for i, a := range codes {
		for _, b := range codes[i+1:] {
			pr := Pair{A: a, B: b, Opening: led.Balance(a, b, start.AddDate(0, 0, -1)), Closing: led.Balance(a, b, end), Earlier: map[string]core.Money{}}
			for _, e := range led.Entries {
				var signed core.Money
				switch {
				case e.OwedBy == a && e.OwedTo == b:
					signed = e.Amount
				case e.OwedBy == b && e.OwedTo == a:
					signed = -e.Amount
				default:
					continue
				}
				if e.NotDebt {
					signed = 0
				}
				if e.Date.Before(start) {
					eq, _ := core.QuarterOf(e.Date.Format(core.PeriodLayout))
					pr.Earlier[eq.String()] += signed
					if pr.Earlier[eq.String()] == 0 {
						delete(pr.Earlier, eq.String())
					}
				} else if !e.Date.After(end) {
					pr.Entries = append(pr.Entries, e)
					pr.New += signed
				}
			}
			if pr.Opening != 0 || pr.Closing != 0 || len(pr.Entries) > 0 {
				r.Pairs = append(r.Pairs, pr)
			}
		}
	}
	return r
}

// Owes renders a balance of "a owes b" (negative: b owes a).
func Owes(a, b string, n core.Money) string {
	switch {
	case n > 0:
		return fmt.Sprintf("%s owes %s %s", a, b, n.SheetString())
	case n < 0:
		return fmt.Sprintf("%s owes %s %s", b, a, (-n).SheetString())
	}
	return "settled"
}
