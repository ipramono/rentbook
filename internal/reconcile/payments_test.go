package reconcile

import (
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func cfg(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func d(m, day int) time.Time { return time.Date(2026, time.Month(m), day, 0, 0, 0, 0, time.UTC) }

func pay(key, acct string, date time.Time, amt core.Money) core.Transaction {
	return core.Transaction{Key: key, AccountID: acct, Date: date, Amount: amt, Category: core.Payment}
}

// A payment cancelled the same day and made again later: the cancelled pair
// is set aside and the second payment still matches its card side.
func TestMatchPaymentsReversals(t *testing.T) {
	txns := []core.Transaction{
		pay("k1", "sp-checking", d(3, 4), -25000), // cancelled
		pay("k1r", "sp-checking", d(3, 4), 25000), // the cancellation
		pay("k2", "sp-checking", d(3, 9), -25000), // paid again
		pay("c2", "sp-card", d(3, 10), 25000),
		pay("c3", "sp-card", d(4, 2), 6100), // card payment returned two days later
		pay("c3r", "sp-card", d(4, 4), -6100),
		pay("k4", "ww-checking", d(5, 1), -800),  // no reversal: wrong account
		pay("k4x", "fk-checking", d(5, 1), 800),  // (not the same account)
		pay("k5", "ww-checking", d(5, 10), -900), // no reversal: refund dated before the payment
		pay("k5x", "ww-checking", d(5, 8), 900),  //
		pay("k6", "fk-checking", d(6, 1), -1200), // no reversal: too late
		pay("k6x", "fk-checking", d(6, 1+MaxPaymentDays+1), 1200),
	}
	p := MatchPayments(cfg(t), txns)
	var got []string
	for _, r := range p.Reversals {
		got = append(got, r.Payment.Key+"/"+r.Reversal.Key)
	}
	if len(got) != 2 || got[0] != "k1/k1r" || got[1] != "c3/c3r" {
		t.Errorf("reversals = %v, want [k1/k1r c3/c3r]", got)
	}
	if len(p.Matches) != 1 || p.Matches[0].Card.Key != "c2" || p.Matches[0].Checking.Key != "k2" {
		t.Errorf("matches = %+v, want c2 matched to k2", p.Matches)
	}
	if len(p.UnmatchedCard) != 0 {
		t.Errorf("unmatched card = %+v", p.UnmatchedCard)
	}
	var unk []string
	for _, k := range p.UnmatchedChecking {
		unk = append(unk, k.Key)
	}
	if len(unk) != 3 {
		t.Errorf("unmatched checking = %v, want k4, k5, k6", unk)
	}
}

func TestMatchPayments(t *testing.T) {
	txns := []core.Transaction{
		pay("c1", "shared-card", d(7, 16), 50000), // WW pays its share
		pay("k1", "ww-checking", d(7, 15), -50000),
		pay("c2", "shared-card", d(8, 16), 30000), // SP pays: not a designated payer
		pay("k2", "sp-checking", d(8, 15), -30000),
		pay("c3", "sp-card", d(8, 15), 12345), // twin amounts: designated payer preferred
		pay("k3", "sp-checking", d(8, 14), -12345),
		pay("k3b", "ww-checking", d(8, 15), -12345),
		pay("c4", "shared-card", d(9, 1), 999),   // no checking side
		pay("k5", "fk-checking", d(9, 2), -777),  // no card side (e.g. a card not in config)
		pay("c6", "shared-card", d(9, 20), 4400), // too far apart (6 days)
		pay("k6", "fk-checking", d(9, 14), -4400),
		{Key: "x", AccountID: "shared-card", Date: d(7, 16), Amount: 50000, Category: core.Utility}, // not a payment
	}
	p := MatchPayments(cfg(t), txns)
	got := map[string]string{}
	for _, m := range p.Matches {
		got[m.Card.Key] = m.Checking.Key
	}
	want := map[string]string{"c1": "k1", "c2": "k2", "c3": "k3"}
	for c, k := range want {
		if got[c] != k {
			t.Errorf("%s matched %q, want %q", c, got[c], k)
		}
	}
	if len(p.Matches) != 3 {
		t.Errorf("matches = %d, want 3", len(p.Matches))
	}
	nd := p.NonDesignated()
	if len(nd) != 1 || nd[0].Card.Key != "c2" {
		t.Errorf("non-designated = %+v", nd)
	}
	keys := func(ts []core.Transaction) map[string]bool {
		m := map[string]bool{}
		for _, t := range ts {
			m[t.Key] = true
		}
		return m
	}
	if uc := keys(p.UnmatchedCard); len(uc) != 2 || !uc["c4"] || !uc["c6"] {
		t.Errorf("unmatched card = %v", uc)
	}
	if uk := keys(p.UnmatchedChecking); len(uk) != 3 || !uk["k5"] || !uk["k6"] || !uk["k3b"] {
		t.Errorf("unmatched checking = %v", uk)
	}
}
