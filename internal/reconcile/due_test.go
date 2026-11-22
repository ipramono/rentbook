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
