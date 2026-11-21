package redact

import (
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func TestCandidates(t *testing.T) {
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	tx := func(d string) core.Transaction {
		return core.Transaction{DescriptionNorm: core.NormalizeDescription(d)}
	}
	got := map[string]string{}
	for _, c := range Candidates(cfg, []core.Transaction{
		tx("Zelle payment from JANE ROE ZJVQSM88UBMS"),
		tx("Zelle payment from PAT EXAMPLE QWERTYUIOPAS"),                        // letters-only code: dropped
		tx("Zelle payment to BRIGHTSPARK HVAC&APPLIANCE REPAIR LLC 44433322211"), // business: not added
		tx("Zelle payment to AL 12345"),                                          // too short: not added
		tx("ORIG CO NAME:X ORIG ID:1 IND ID:2 IND NAME:RICHARD ROE TRN: 9TC"),
		tx("ORIG CO NAME:Y IND NAME:ACME CONSULTING LLC-A1L"),
		tx("ORIG CO NAME:W IND NAME:DEMO HOLDINGS LLC 0123456789 TRN: 1"),       // tail with digits: cut
		tx("ORIG CO NAME:V IND NAME:DEMO HOLDINGS LLC SAMPLETON CPAS - INV #1"), // " - ": cut; redundant
		tx("ORIG CO NAME:Z IND NAME:SOME OWNER PRAM..."),
		tx("Online Transfer to CHK ...5551 transaction#: 1"),
		tx("Payment to Chase card ending in 5552 09/15"),
		tx("Online Realtime Transfer to Personal Checking BOA ####5553"),
	}) {
		got[c.Text] = c.Source
	}
	want := map[string]string{
		"JANE ROE":          "zelle counterparty",
		"PAT EXAMPLE":       "zelle counterparty",
		"RICHARD ROE":       "ach ind name",
		"ACME CONSULTING":   "ach ind name",
		"DEMO HOLDINGS LLC": "ach ind name",
		"SOME OWNER PRAM":   "ach ind name",
		"5551":              "account reference",
		"5552":              "account reference",
		"5553":              "account reference",
		"DEMO PARTNERSHIP":  "config: entity",
		"PROPERTY C":        "config: property",
		"0101":              "config: account sp-checking",
		"00303":             "config: account shared-card",
	}
	for text, src := range want {
		if got[text] != src {
			t.Errorf("%q: source %q, want %q", text, got[text], src)
		}
	}
	for _, not := range []string{"BRIGHTSPARK HVAC&APPLIANCE REPAIR LLC", "AL", "LLC", "PAT EXAMPLE QWERTYUIOPAS", "DEMO HOLDINGS LLC SAMPLETON CPAS"} {
		if _, ok := got[not]; ok {
			t.Errorf("%q should not be a candidate", not)
		}
	}
}

func TestAllowAndHas(t *testing.T) {
	d, _ := ParseDenyList(strings.NewReader("Jane Roe\n"))
	if err := d.Add(strings.NewReader("# gen\nJohn Doe\n5552\n"), "auto.txt"); err != nil {
		t.Fatal(err)
	}
	if err := d.Allow(strings.NewReader("5552\n")); err != nil {
		t.Fatal(err)
	}
	if _, hit := d.Hit("card ending in 5552"); hit {
		t.Error("allowed entry must not block")
	}
	if file, line, hit := d.HitWhere("paid JOHN  doe"); !hit || file != "auto.txt" || line != 2 {
		t.Errorf("HitWhere = %q %d %v", file, line, hit)
	}
	if !d.Has("jane  roe") || d.Has("jane") {
		t.Error("Has should match whole entries only")
	}
}
