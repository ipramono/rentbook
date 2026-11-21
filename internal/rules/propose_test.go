package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/core"
)

func TestCandidatePattern(t *testing.T) {
	tests := []struct{ desc, want string }{
		{"ORIG CO NAME:FAKEBANK MORTGAGE ORIG ID:4028921186 DESC DATE:091026 CO ENTRY DESCR:PAYMENTS SEC:WEB TRACE#:617", "ORIG CO NAME:FAKEBANK MORTGAGE"},
		{"Zelle payment from JANE ROE ZJVQSM88UBMS", "ZELLE PAYMENT FROM JANE ROE"},
		{"Zelle payment to BOB HANDY 28390808658", "ZELLE PAYMENT TO BOB HANDY"},
		{"Online Payment 30920156236 To Fire Protection, Inc 09/22", "TO FIRE PROTECTION, INC"},
		{"HARDWARE DEPOT #3MV4", "HARDWARE DEPOT"},
		{"GREENLEAF LANDSCAPI...", "GREENLEAF LANDSCAPI"},
		{"AMAZON PRIME*AB12CD", "AMAZON PRIME"}, // code glued on with *
		{"INTUIT *QBooks Online", "INTUIT *QBOOKS ONLINE"},
		{"CITY WATER UTIL 800-555-0100", "CITY WATER UTIL"},
	}
	for _, tt := range tests {
		norm := core.NormalizeDescription(tt.desc)
		got := CandidatePattern(norm)
		if got != tt.want {
			t.Errorf("CandidatePattern(%q) = %q, want %q", tt.desc, got, tt.want)
		}
		if !strings.Contains(norm, got) {
			t.Errorf("candidate %q is not a substring of %q", got, norm)
		}
	}
}

func TestProposeCategory(t *testing.T) {
	e := load(t, `
category_rules:
  - { match: "FIRE", category: Admin }
  - { match: "COSTCO", category: Operating Supply }
  - { regex: "ACME.*SERVICES", category: Utility }
`)
	// Plain case: new rule wins by length.
	p := ProposeCategory(e, in("fk-checking", -248, "ZEPHYR HOLDINGS 8841"), core.Admin)
	if FormatSpec(p.Spec) != `{ match: "ZEPHYR HOLDINGS", category: "Admin" }` || p.Warning != "" {
		t.Errorf("got %s (%s)", FormatSpec(p.Spec), p.Warning)
	}
	// Tie on length with a different category: account condition added to win.
	p = ProposeCategory(e, in("sp-card", -1, "COSTCO 1234"), core.Meals)
	if len(p.Spec.Account) != 1 || p.Spec.Account[0] != "sp-card" || p.Warning != "" {
		t.Errorf("tie should add the account: %s (%s)", FormatSpec(p.Spec), p.Warning)
	}
	// A longer existing rule wins anyway: warn.
	p = ProposeCategory(e, in("fk-checking", -1, "ACME 1 FIRE PROTECTION SERVICES"), core.RepairMaintenance)
	if p.Warning == "" {
		t.Errorf("expected a warning, got %s", FormatSpec(p.Spec))
	}
}

func TestProposeProperty(t *testing.T) {
	cfg := exampleCfg(t)
	e := load(t, `
property_rules:
  - { match: "GREENLEAF", account: shared-card, by_amount: { "-150": WW }, tolerance: 5% }
`)
	if _, ok := ProposeProperty(e, cfg, in("sp-checking", -1, "X"), "SP"); ok {
		t.Error("no proposal when the account default already gives the property")
	}
	p, ok := ProposeProperty(e, cfg, in("sp-checking", -35000, "Online Payment 1 To Ace Plumbing, Inc 05/12"), "WW")
	if !ok || FormatSpec(p.Spec) != `{ match: "TO ACE PLUMBING, INC", account: sp-checking, property: WW }` || p.Warning != "" {
		t.Errorf("got %s (%s)", FormatSpec(p.Spec), p.Warning)
	}
	// Amount split rules are longer/more specific: warn instead of fighting them.
	p, ok = ProposeProperty(e, cfg, in("shared-card", -9999, "GREENLEAF"), "FK")
	if !ok || p.Warning == "" {
		t.Errorf("expected a warning for an amount-split vendor: %s", FormatSpec(p.Spec))
	}
}

func TestPreview(t *testing.T) {
	e := load(t, `
category_rules:
  - { match: "HARDWARE", category: Operating Supply }
`)
	p := ProposeCategory(e, in("sp-card", -1, "HARDWARE DEPOT #1"), core.RepairMaintenance)
	inputs := []Input{in("sp-card", -1, "HARDWARE DEPOT #2"), in("sp-card", -1, "HARDWARE STORE"), in("sp-card", -1, "OTHER")}
	matched, changed := e.Preview(p, inputs, nil)
	if matched != 1 || changed != 1 {
		t.Errorf("matched %d changed %d, want 1 1", matched, changed)
	}
}

func TestAppendRule(t *testing.T) {
	cfg := exampleCfg(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.yaml")
	orig := "# my rules\ncategory_rules:\n  - { match: \"AMAZON\", category: Operating Supply }   # kept\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, err := AppendRule(path, cfg, Proposal{Kind: "category", Spec: RuleSpec{Match: `QUOTE "X"`, Category: "Admin"}}, "added by review 2026-11-21")
	if err != nil {
		t.Fatal(err)
	}
	if got := eng.Category(in("sp-card", -1, `quote "x" here`)); got.Category != core.Admin {
		t.Errorf("new rule not active: %+v", got)
	}
	eng, err = AppendRule(path, cfg, Proposal{Kind: "property", Spec: RuleSpec{Match: "ACE", Account: StringList{"sp-checking"}, Property: "WW"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	for _, want := range []string{"# my rules", "# kept", `{ match: "QUOTE \"X\"", category: "Admin" }   # added by review 2026-11-21`, "property_rules:\n  - { match: \"ACE\", account: sp-checking, property: WW }"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if eng.Property(in("sp-checking", -1, "ACE"), "SP").Property != "WW" {
		t.Error("property rule not active")
	}
	// An invalid addition leaves the file untouched.
	before, _ := os.ReadFile(path)
	if _, err := AppendRule(path, cfg, Proposal{Kind: "category", Spec: RuleSpec{Match: "Y", Category: "Groceries"}}, ""); err == nil {
		t.Error("invalid rule should be refused")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("file changed despite a refused rule")
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".rules-*"))
	if len(leftovers) != 0 {
		t.Errorf("temp files left behind: %v", leftovers)
	}
}
