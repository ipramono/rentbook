// Package reconcile matches card payments to the checking payments that fund
// them, pairs transfers, and derives what properties owe each other
// (SPEC.md §6-7). It is pure: it works on categorized transactions.
package reconcile

import (
	"sort"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// MaxPaymentDays is how far apart the two sides of a card payment may be dated.
const MaxPaymentDays = 5

// Match pairs a card-side payment with the checking payment that funded it.
type Match struct {
	Card, Checking core.Transaction
	Days           int
	Designated     bool // the checking account is one of the card's configured payers
}

// Payments is the result of payment matching.
type Payments struct {
	Matches           []Match
	UnmatchedCard     []core.Transaction // card payments no checking payment explains
	UnmatchedChecking []core.Transaction // checking "Payment" rows no card payment explains
	Reversals         []Reversal         // payments undone on the same account; neither side is matched
}

// Reversal is a payment and the row that undid it: same account, opposite
// sign, same amount, dated the same day or up to MaxPaymentDays later (a bank
// "Cancelled" or returned payment). Together they net to zero.
type Reversal struct {
	Payment, Reversal core.Transaction
}

// NonDesignated returns matches paid from an account not configured to pay that card.
func (p Payments) NonDesignated() []Match {
	var out []Match
	for _, m := range p.Matches {
		if !m.Designated {
			out = append(out, m)
		}
	}
	return out
}

// ByCardKey indexes matches by the card-side transaction key.
func (p Payments) ByCardKey() map[string]Match {
	out := make(map[string]Match, len(p.Matches))
	for _, m := range p.Matches {
		out[m.Card.Key] = m
	}
	return out
}

func days(a, b time.Time) int {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return int(d.Hours() / 24)
}

// MatchPayments pairs card-side payments (category Payment, money in, on a
// card account) with checking-side payments (category Payment, money out,
// on a checking account): same absolute amount, dates within MaxPaymentDays,
// one-to-one. Designated payers win over others, then the closest date.
func MatchPayments(cfg *config.Config, txns []core.Transaction) Payments {
	acctType := map[string]string{}
	payers := map[string]map[string]bool{} // card -> designated checking accounts
	for _, a := range cfg.Accounts {
		acctType[a.ID] = a.Type
		payers[a.ID] = map[string]bool{}
		for _, chk := range a.Payers {
			payers[a.ID][chk] = true
		}
	}
	var p Payments
	var pays []core.Transaction
	for _, t := range txns {
		if t.Category == core.Payment {
			pays = append(pays, t)
		}
	}
	p.Reversals, pays = reversals(acctType, pays)
	var cards, checks []core.Transaction
	for _, t := range pays {
		switch {
		case acctType[t.AccountID] == "card" && t.Amount > 0:
			cards = append(cards, t)
		case acctType[t.AccountID] == "checking" && t.Amount < 0:
			checks = append(checks, t)
		}
	}
	type cand struct {
		ci, ki     int
		designated bool
		days       int
	}
	var cands []cand
	for ci, c := range cards {
		for ki, k := range checks {
			if c.Amount != -k.Amount {
				continue
			}
			if d := days(c.Date, k.Date); d <= MaxPaymentDays {
				cands = append(cands, cand{ci, ki, payers[c.AccountID][k.AccountID], d})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.designated != b.designated {
			return a.designated
		}
		if a.days != b.days {
			return a.days < b.days
		}
		if cards[a.ci].Key != cards[b.ci].Key {
			return cards[a.ci].Key < cards[b.ci].Key
		}
		return checks[a.ki].Key < checks[b.ki].Key
	})
	usedC, usedK := make([]bool, len(cards)), make([]bool, len(checks))
	for _, c := range cands {
		if usedC[c.ci] || usedK[c.ki] {
			continue
		}
		usedC[c.ci], usedK[c.ki] = true, true
		p.Matches = append(p.Matches, Match{Card: cards[c.ci], Checking: checks[c.ki], Days: c.days, Designated: c.designated})
	}
	for i, c := range cards {
		if !usedC[i] {
			p.UnmatchedCard = append(p.UnmatchedCard, c)
		}
	}
	for i, k := range checks {
		if !usedK[i] {
			p.UnmatchedChecking = append(p.UnmatchedChecking, k)
		}
	}
	sort.Slice(p.Matches, func(i, j int) bool { return p.Matches[i].Card.Date.Before(p.Matches[j].Card.Date) })
	return p
}

// reversals pairs each payment with the row that undid it and returns the
// pairs and the payments left over. On a card the payment is money in and its
// reversal money out; on checking it is the other way round. Each row pairs
// at most once, closest date first, so a payment made again after a
// cancellation still matches its card side.
func reversals(acctType map[string]string, pays []core.Transaction) ([]Reversal, []core.Transaction) {
	isPayment := func(t core.Transaction) bool {
		switch acctType[t.AccountID] {
		case "card":
			return t.Amount > 0
		case "checking":
			return t.Amount < 0
		}
		return false
	}
	type cand struct{ pi, ri, days int }
	var cands []cand
	for pi, a := range pays {
		if !isPayment(a) {
			continue
		}
		for ri, b := range pays {
			if b.AccountID != a.AccountID || b.Amount != -a.Amount || b.Date.Before(a.Date) {
				continue
			}
			if d := days(b.Date, a.Date); d <= MaxPaymentDays {
				cands = append(cands, cand{pi, ri, d})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.days != b.days {
			return a.days < b.days
		}
		if pays[a.pi].Key != pays[b.pi].Key {
			return pays[a.pi].Key < pays[b.pi].Key
		}
		return pays[a.ri].Key < pays[b.ri].Key
	})
	used := make([]bool, len(pays))
	var out []Reversal
	for _, c := range cands {
		if used[c.pi] || used[c.ri] {
			continue
		}
		used[c.pi], used[c.ri] = true, true
		out = append(out, Reversal{Payment: pays[c.pi], Reversal: pays[c.ri]})
	}
	var left []core.Transaction
	for i, t := range pays {
		if !used[i] {
			left = append(left, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Payment.Date.Before(out[j].Payment.Date) })
	return out, left
}
