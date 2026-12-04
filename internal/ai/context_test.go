package ai_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/importer"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

func fixtureBooks(t *testing.T) (*config.Config, []core.Transaction) {
	t.Helper()
	ctx := context.Background()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, _ := rules.LoadFile("../../examples/rules.yaml", cfg)
	st := memstore.New()
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	for _, f := range files {
		data, _ := os.ReadFile(f)
		if _, err := importer.ImportFile(ctx, cfg, st, "", f, data, time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := categorize.Run(ctx, cfg, eng, st); err != nil {
		t.Fatal(err)
	}
	all, _ := st.Transactions(ctx, store.Filter{})
	return cfg, all
}

func TestFindSimilar(t *testing.T) {
	cfg, all := fixtureBooks(t)
	var rent core.Transaction
	for _, x := range all {
		if strings.HasPrefix(x.DescriptionNorm, "ZELLE PAYMENT FROM JANE ROE") {
			rent = x
			break
		}
	}
	sim := ai.FindSimilar(cfg, rent, all, 5, nil)
	if len(sim) != 5 {
		t.Fatalf("similar = %d", len(sim))
	}
	for _, s := range sim {
		if s.Category != "Income" || !strings.HasPrefix(s.Description, "ZELLE PAYMENT FROM <PERSON>") {
			t.Errorf("unexpected precedent: %+v", s)
		}
	}
	var unknown core.Transaction
	for _, x := range all {
		if strings.HasPrefix(x.DescriptionNorm, "ZEPHYR") {
			unknown = x
		}
	}
	if got := ai.FindSimilar(cfg, unknown, all, 5, nil); len(got) != 0 {
		t.Errorf("a vendor never seen before has no precedent, got %+v", got)
	}
}

func TestContextPackIsRedactedAndComplete(t *testing.T) {
	cfg, all := fixtureBooks(t)
	pack := ai.BuildContext(cfg, all, "Deposits are Security Deposit.", time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC), nil)
	for _, want := range []string{"# Bookkeeping context", "## Conventions", "Security Deposit", "## Properties",
		"- **SP**: accounts: checking, card.", "- **FK**: accounts: checking; also a shared card (with WW). Only partly kept",
		"## The owner's notes\n\nDeposits are Security Deposit.", "ZELLE PAYMENT FROM <PERSON>", "(not decided yet)"} {
		if !strings.Contains(pack, want) {
			t.Errorf("pack missing %q", want)
		}
	}
	rows := 0
	for _, l := range strings.Split(pack, "\n") {
		if strings.HasPrefix(l, "2026-") || strings.HasPrefix(l, "2025-") {
			rows++
		}
	}
	if rows != len(all) {
		t.Errorf("rows = %d, want every transaction (%d)", rows, len(all))
	}
	banned := []string{"JANE ROE", "JOHN DOE", "ALEX SAMPLE", "PAT EXAMPLE", "CASEY TESTER", "SAM HELPER", "BOB HANDY",
		"D EMO", "DEMO PARTNERSHIP", "Chase 0101", "Ink 0202", "Amex 00303", "0909", "sp-checking", "Property A"}
	for _, b := range banned {
		if strings.Contains(strings.ToUpper(pack), strings.ToUpper(b)) {
			t.Errorf("pack leaks %q", b)
		}
	}
	if m := regexp.MustCompile(`\d{4,}`).FindAllString(regexp.MustCompile(`20\d\d-\d\d`).ReplaceAllString(pack, ""), 3); len(m) > 0 {
		t.Errorf("pack has digit runs %v", m)
	}
	for _, x := range all {
		if amt := strings.TrimPrefix(x.Amount.BankString(), "-"); strings.Contains(amt, ".") && strings.Contains(pack, amt) {
			t.Errorf("pack contains an exact amount %s", amt)
			break
		}
	}
}
