package report

import (
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func bal(m core.Money) *core.Money { return &m }

func row(acct string, y, mo, d int, amt, balance core.Money) core.Transaction {
	date := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	return core.Transaction{Key: date.String() + acct + amt.BankString(), AccountID: acct, Date: date, Amount: amt, Balance: bal(balance), Period: date.Format(core.PeriodLayout)}
}

func TestNoActivityConfirmedByBalance(t *testing.T) {
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	q2 := core.Quarter{Year: 2026, Q: 2}
	quiet := []core.Transaction{
		row("fk-checking", 2026, 3, 2, -1500, 164700),  // last row before Q2: balance 1647.00
		row("fk-checking", 2026, 7, 21, 28500, 193200), // first row after Q2: 1932.00 - 285.00 = 1647.00
	}
	if c := BuildStatus(cfg, quiet, q2, "").AccountCoverage("fk-checking", now); c.State != CoverageNoActivity {
		t.Errorf("unchanged balance should confirm no activity, got %+v", c)
	}
	gap := []core.Transaction{
		row("fk-checking", 2026, 3, 2, -1500, 164700),
		row("fk-checking", 2026, 7, 21, 28500, 200000), // 2000.00 - 285.00 = 1715.00: money moved in Q2
	}
	if c := BuildStatus(cfg, gap, q2, "").AccountCoverage("fk-checking", now); c.State != CoverageMissing {
		t.Errorf("a changed balance means rows are missing, got %+v", c)
	}
	// Several rows on the boundary days, in any order: any matching pair proves it.
	sameDay := []core.Transaction{
		row("fk-checking", 2026, 3, 2, -100, 160000),
		row("fk-checking", 2026, 3, 2, -1500, 164700),
		row("fk-checking", 2026, 7, 21, 28500, 193200),
		row("fk-checking", 2026, 7, 21, -200, 193000),
	}
	if c := BuildStatus(cfg, sameDay, q2, "").AccountCoverage("fk-checking", now); c.State != CoverageNoActivity {
		t.Errorf("same-day rows: %+v", c)
	}
	// No balances (a card): can't be proven, stays missing.
	card := []core.Transaction{
		{Key: "a", AccountID: "sp-card", Date: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), Amount: -100, Period: "2026-03"},
		{Key: "b", AccountID: "sp-card", Date: time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC), Amount: -100, Period: "2026-07"},
	}
	if c := BuildStatus(cfg, card, q2, "").AccountCoverage("sp-card", now); c.State != CoverageMissing {
		t.Errorf("a card without balances can't be confirmed: %+v", c)
	}
	// The current, unfinished quarter is never 'confirmed' early.
	q4 := core.Quarter{Year: 2026, Q: 4}
	if c := BuildStatus(cfg, quiet, q4, "").AccountCoverage("fk-checking", now); c.State == CoverageNoActivity {
		t.Errorf("an unfinished quarter can't be confirmed quiet: %+v", c)
	}
}
