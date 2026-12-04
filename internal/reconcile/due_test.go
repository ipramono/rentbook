package reconcile

import (
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/core"
)

func tr(key, acct, prop string, date time.Time, amt core.Money, cat core.Category) core.Transaction {
	return core.Transaction{Key: key, AccountID: acct, Property: prop, Date: date, Amount: amt, Category: cat}
}

func find(l Ledger, kind, by, to string) *Entry {
	for i, e := range l.Entries {
		if e.Kind == kind && e.OwedBy == by && e.OwedTo == to {
			return &l.Entries[i]
		}
	}
	return nil
}

func TestPaidForBothDirections(t *testing.T) {
	l := DueToFrom(cfg(t), []core.Transaction{
		tr("a", "sp-checking", "WW", d(5, 12), -35000, core.RepairMaintenance), // SP paid WW's expense
		tr("b", "ww-checking", "FK", d(5, 13), 20000, core.Income),             // WW received FK's income
		tr("c", "sp-checking", "SP", d(5, 14), -100, core.Admin),               // own: nothing
	}, d(9, 30))
	if e := find(l, KindPaidFor, "WW", "SP"); e == nil || e.Amount != 35000 {
		t.Errorf("WW owes SP 350: %+v", l.Entries)
	}
	if e := find(l, KindPaidFor, "WW", "FK"); e == nil || e.Amount != 20000 {
		t.Errorf("WW owes FK 200 (it holds FK's income): %+v", l.Entries)
	}
	if len(l.Entries) != 2 {
		t.Errorf("entries = %d, want 2", len(l.Entries))
	}
}

func TestCardSharesUnpaidStaleAndRefund(t *testing.T) {
	txns := []core.Transaction{
		tr("w1", "shared-card", "WW", d(6, 3), -10000, core.Utility),
		tr("f1", "shared-card", "FK", d(6, 8), -12000, core.Landscaping),
		tr("w2", "shared-card", "WW", d(6, 20), 2500, core.RepairMaintenance), // refund: reduces WW's own unpaid
		tr("p1", "shared-card", "WW", d(7, 16), 7500, core.Payment),           // WW pays its net share exactly
		tr("f2", "shared-card", "FK", d(9, 8), -12000, core.Landscaping),
	}
	l := DueToFrom(cfg(t), txns, d(9, 30))
	if len(l.Entries) != 0 {
		t.Errorf("each property paid its own share or nothing: no debts expected, got %+v", l.Entries)
	}
	if len(l.Unpaid) != 1 || l.Unpaid[0].Property != "FK" || l.Unpaid[0].Amount != 24000 || !l.Unpaid[0].Stale || !l.Unpaid[0].Oldest.Equal(d(6, 8)) {
		t.Errorf("FK should have 240 unpaid, oldest 6/8, stale: %+v", l.Unpaid)
	}
	// As of an earlier date, the September charge doesn't exist yet and nothing is stale.
	early := DueToFrom(cfg(t), txns, d(7, 31))
	if len(early.Unpaid) != 1 || early.Unpaid[0].Amount != 12000 || early.Unpaid[0].Stale {
		t.Errorf("as of 7/31: %+v", early.Unpaid)
	}
}

func TestOverpaymentWithoutAMatchingStatementGoesOldestFirst(t *testing.T) {
	l := DueToFrom(cfg(t), []core.Transaction{
		tr("w1", "shared-card", "WW", d(6, 3), -5000, core.Utility),
		tr("f1", "shared-card", "FK", d(6, 1), -3000, core.Landscaping),
		tr("f2", "shared-card", "FK", d(6, 9), -3000, core.Landscaping),
		tr("p1", "shared-card", "WW", d(7, 15), 9000, core.Payment), // own 50 + 40 for others (FK has 30, 60: no exact fit)
	}, d(7, 31))
	if e := find(l, KindCardShare, "FK", "WW"); e == nil || e.Amount != 4000 || len(e.Keys) != 3 {
		t.Errorf("FK owes WW 40 covering two FK charges: %+v", l.Entries)
	}
}

func TestTransfers(t *testing.T) {
	l := DueToFrom(cfg(t), []core.Transaction{
		tr("o1", "fk-checking", "FK", d(2, 9), -40000, core.Transfer),
		tr("i1", "sp-checking", "SP", d(2, 10), 40000, core.Transfer),
		tr("o2", "sp-checking", "SP", d(3, 1), -500, core.Transfer), // other side not imported
	}, d(3, 31))
	if e := find(l, KindTransfer, "SP", "FK"); e == nil || e.Amount != 40000 {
		t.Errorf("SP owes FK 400: %+v", l.Entries)
	}
	if len(l.UnpairedTransfers) != 1 || l.UnpairedTransfers[0].Key != "o2" {
		t.Errorf("unpaired = %+v", l.UnpairedTransfers)
	}
	if b := l.Balance("SP", "FK", d(3, 31)); b != 40000 {
		t.Errorf("balance SP->FK = %d", b)
	}
	if b := l.Balance("FK", "SP", d(3, 31)); b != -40000 {
		t.Errorf("balance FK->SP = %d", b)
	}
}

// TestTransferNotDebt: an explained transfer between properties stays listed
// but counts toward no balance, in its own quarter or carried into the next.
// Explaining an unrelated row changes nothing.
func TestTransferNotDebt(t *testing.T) {
	txns := []core.Transaction{
		tr("o1", "fk-checking", "FK", d(2, 9), -40000, core.Transfer),
		tr("i1", "sp-checking", "SP", d(2, 9), 40000, core.Transfer),
		tr("o2", "ww-checking", "WW", d(2, 20), -7000, core.Transfer),
		tr("i2", "sp-checking", "SP", d(2, 21), 7000, core.Transfer),
	}
	q1 := core.Quarter{Year: 2026, Q: 1}
	for _, ex := range []map[string]bool{{"o1": true}, {"i1": true}} {
		r := Report(cfg(t), txns, q1, d(11, 23), ex)
		var fk, ww *Pair
		for i, p := range r.Pairs {
			switch p.A + p.B {
			case "SPFK", "FKSP":
				fk = &r.Pairs[i]
			case "SPWW", "WWSP":
				ww = &r.Pairs[i]
			}
		}
		if fk == nil || fk.Closing != 0 || fk.New != 0 || len(fk.Entries) != 1 || !fk.Entries[0].NotDebt {
			t.Errorf("%v: SP/FK should be settled with the transfer listed as not a debt: %+v", ex, fk)
		}
		if ww == nil || ww.Closing == 0 || ww.Entries[0].NotDebt {
			t.Errorf("%v: SP/WW transfer is still a debt: %+v", ex, ww)
		}
	}
	q2 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 2}, d(11, 23), map[string]bool{"o1": true})
	for _, p := range q2.Pairs {
		if (p.A == "FK" || p.B == "FK") && (p.Opening != 0 || len(p.Earlier) != 0) {
			t.Errorf("nothing carries into Q2 for FK: %+v", p)
		}
	}
	if r := Report(cfg(t), txns, q1, d(11, 23), map[string]bool{"zz": true}); r.Pairs[0].Closing == 0 && r.Pairs[1].Closing == 0 {
		t.Errorf("unrelated explanation changed balances: %+v", r.Pairs)
	}
}

// TestReportCarriedNewAndAging: a pair's opening balance is broken down by the
// quarter its entries came from, this quarter's entries are summed as New, a
// card share carries the dates of the charges it covered, and unpaid shares
// in a running quarter are aged as of today, not the quarter's end.
func TestReportCarriedNewAndAging(t *testing.T) {
	txns := []core.Transaction{
		tr("q1", "sp-checking", "WW", d(2, 10), -40000, core.RepairMaintenance), // Q1: WW owes SP 400
		tr("w1", "shared-card", "SP", d(3, 18), -16000, core.Admin),             // Q1 charge: SP's item on WW's card
		tr("p1", "shared-card", "WW", d(4, 8), 16000, core.Payment),             // Q2: WW's payment covers it
		tr("q3", "sp-checking", "WW", d(8, 5), -5000, core.Utility),             // Q3: WW owes SP 50 more
		tr("c4", "shared-card", "FK", d(10, 30), -9000, core.Landscaping),       // Q4: unpaid FK charge
	}
	for i := range txns {
		txns[i].Period = txns[i].Date.Format(core.PeriodLayout)
	}
	q3 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 3}, d(11, 23), nil)
	var sw *Pair
	for i, p := range q3.Pairs {
		if (p.A == "SP" && p.B == "WW") || (p.A == "WW" && p.B == "SP") {
			sw = &q3.Pairs[i]
		}
	}
	if sw == nil {
		t.Fatalf("no SP/WW pair: %+v", q3.Pairs)
	}
	sign := core.Money(1)
	if sw.A == "SP" {
		sign = -1 // amounts are "A owes B"; WW owes SP is negative when A is SP
	}
	if sw.Earlier["2026Q1"] != sign*40000 || sw.Earlier["2026Q2"] != -sign*16000 || len(sw.Earlier) != 2 {
		t.Errorf("carried by quarter: %+v", sw.Earlier)
	}
	if sw.New != sign*5000 || sw.Closing != sw.Opening+sw.New {
		t.Errorf("new %v, opening %v, closing %v", sw.New, sw.Opening, sw.Closing)
	}
	q2 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 2}, d(11, 23), nil)
	found := false
	for _, p := range q2.Pairs {
		for _, e := range p.Entries {
			if e.Kind == KindCardShare {
				found = true
				if !e.ChargesFrom.Equal(d(3, 18)) || !e.ChargesTo.Equal(d(3, 18)) || !e.Date.Equal(d(4, 8)) {
					t.Errorf("card share should keep the charge date: %+v", e)
				}
			}
		}
	}
	if !found {
		t.Error("expected a card share in Q2")
	}
	// The 3/18 charge was unpaid at Q1's end but paid 4/8: a finished Q1
	// leaves it out and counts it as paid since.
	if q1 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 1}, d(11, 23), nil); len(q1.Unpaid) != 0 || q1.PaidSince != 1 {
		t.Errorf("Q1 unpaid = %+v, paid since %d; want none shown, 1 paid since", q1.Unpaid, q1.PaidSince)
	}
	// Viewed on 3/31, before the payment, Q1 is still running and shows it.
	if q1 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 1}, d(3, 31), nil); len(q1.Unpaid) != 1 || q1.PaidSince != 0 {
		t.Errorf("Q1 as of 3/31 = %+v", q1.Unpaid)
	}
	// 10/30 charge: 24 days old on 11/23, so not stale while Q4 runs; stale once Q4 is over.
	if q4 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 4}, d(11, 23), nil); len(q4.Unpaid) != 1 || q4.Unpaid[0].Stale {
		t.Errorf("running quarter ages as of today: %+v", q4.Unpaid)
	}
	if q4 := Report(cfg(t), txns, core.Quarter{Year: 2026, Q: 4}, time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), nil); len(q4.Unpaid) != 1 || !q4.Unpaid[0].Stale {
		t.Errorf("a finished quarter ages as of its end: %+v", q4.Unpaid)
	}
}
