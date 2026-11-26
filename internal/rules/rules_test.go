package rules

import (
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func exampleCfg(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func load(t *testing.T, y string) *Engine {
	t.Helper()
	e, err := Load([]byte(y), exampleCfg(t))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func in(acct string, amount core.Money, desc string) Input {
	return Input{AccountID: acct, Amount: amount, DescNorm: core.NormalizeDescription(desc)}
}

func TestCategoryPrecedence(t *testing.T) {
	e := load(t, `
category_rules:
  - { match: "amazon", category: Operating Supply }
  - { match: "AMAZON PRIME", category: Admin }
  - { match: "ZELLE PAYMENT FROM", direction: in, category: Income }
  - { match: "ZELLE PAYMENT", category: Repair & Maintenance }
  - { match: "COSTCO", category: Operating Supply }
  - { regex: "COST.O", category: Meals Expense }
  - { match: "HARDWARE", category: Repair & Maintenance }
  - { match: "HARDWARE", account: sp-card, category: Capital Expenditure }
  - { match: "TAX", category: Admin }
  - { match: "TAX", amount: { min: -10000, max: -1000 }, category: Property Tax }
  - { match: "FEE", amount: -15, category: Admin }
  - { match: "same", category: Utility }
  - { regex: "s.me", category: Utility }
`)
	tests := []struct {
		name     string
		in       Input
		want     core.Category
		conflict bool
	}{
		{"longer match wins regardless of file order", in("sp-card", -1499, "Amazon Prime*AB12"), core.Admin, false},
		{"shorter still applies alone", in("sp-card", -2000, "AMAZON MKTPL*X"), core.OperatingSupply, false},
		{"case and whitespace insensitive", in("sp-card", -2000, "  amazon   mktpl "), core.OperatingSupply, false},
		{"direction in", in("sp-checking", 166000, "Zelle payment from JANE ROE"), core.Income, false},
		{"direction filters out, shorter rule applies", in("sp-checking", -100, "Zelle payment from JANE ROE"), core.RepairMaintenance, false},
		{"tie with different categories -> conflict", in("sp-card", -8743, "COSTCO WHSE #0412"), "", true},
		{"tie, same length, more conditions wins", in("sp-card", -100, "HARDWARE DEPOT"), core.CapitalExpenditure, false},
		{"condition not met -> fewer-condition rule", in("shared-card", -100, "HARDWARE DEPOT"), core.RepairMaintenance, false},
		{"amount range wins when inside", in("sp-checking", -612000, "COUNTY TAX"), core.PropertyTax, false},
		{"amount range: outside -> plain rule", in("sp-checking", -50, "COUNTY TAX"), core.Admin, false},
		{"exact amount", in("sp-checking", -1500, "MONTHLY FEE"), core.Admin, false},
		{"exact amount mismatch", in("sp-checking", -1600, "MONTHLY FEE"), "", false},
		{"tie with same category is not a conflict", in("sp-card", -1, "SAME THING"), core.Utility, false},
		{"no match", in("sp-card", -1, "ZEPHYR HOLDINGS"), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.Category(tt.in)
			if got.Category != tt.want || (len(got.Conflict) > 0) != tt.conflict {
				t.Errorf("got %+v, want %q conflict=%v", got, tt.want, tt.conflict)
			}
			if got.Decided() && got.RuleID == "" {
				t.Error("decided without provenance")
			}
		})
	}
}

func TestRegexMatchLengthIsSpan(t *testing.T) {
	e := load(t, `
category_rules:
  - { match: "ACE", category: Admin }
  - { regex: "ACE PLUMB\\w*", category: Repair & Maintenance }
`)
	if got := e.Category(in("sp-checking", -1, "Online Payment 1 To Ace Plumbing, Inc")); got.Category != core.RepairMaintenance {
		t.Errorf("regex span (12) should beat literal (3): %+v", got)
	}
}

func TestPropertyRules(t *testing.T) {
	e := load(t, `
property_rules:
  - match: "GREENLEAF"
    account: shared-card
    by_amount: { "-150.00": WW, "-120": FK }
  - { match: "ACE PLUMBING", account: sp-checking, property: WW }
`)
	tests := []struct {
		name      string
		in        Input
		def, want string
		ambiguous bool
	}{
		{"split by amount: WW", in("shared-card", -15000, "GREENLEAF LANDSCAPING ANYTOWN WA"), "WW", "WW", false},
		{"split by amount: FK", in("shared-card", -12000, "GREENLEAF LANDSCAPING"), "WW", "FK", false},
		{"unknown amount -> review, never guessed", in("shared-card", -18500, "GREENLEAF LANDSCAPING"), "WW", "WW", true},
		{"same vendor on another account keeps its default", in("sp-card", -14000, "GREENLEAF LANDSCAPI..."), "SP", "SP", false},
		{"simple property rule", in("sp-checking", -35000, "Online Payment 1 To Ace Plumbing, Inc"), "SP", "WW", false},
		{"no rule -> account default", in("fk-checking", -1, "X"), "FK", "FK", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.Property(tt.in, tt.def)
			if got.Property != tt.want || got.Ambiguous != tt.ambiguous {
				t.Errorf("got %+v, want %s ambiguous=%v", got, tt.want, tt.ambiguous)
			}
			if got.Ambiguous && got.Reason == "" {
				t.Error("ambiguous without a reason")
			}
		})
	}
}

// card_member is one condition like the others: with the same match it beats
// a rule with fewer conditions, doesn't apply to other card members or rows
// without one, and a tie with a disagreeing rule still goes to review.
func TestCardMemberCondition(t *testing.T) {
	const amountRule = `
property_rules:
  - match: "GREENLEAF"
    account: shared-card
    by_amount: { "-150.00": WW }
`
	tie := load(t, amountRule+"  - { match: \"GREENLEAF\", account: shared-card, card_member: demo, property: SP }\n")
	x := in("shared-card", -15000, "GREENLEAF LANDSCAPING")
	x.CardMember = "demo"
	if got := tie.Property(x, "WW"); !got.Ambiguous {
		t.Errorf("tied rules that disagree should go to review, got %+v", got)
	}
	e := load(t, amountRule+"  - { match: \"GREENLEAF\", account: shared-card, card_member: demo, direction: out, property: SP }\n")
	withMember := func(m string) Input {
		x := in("shared-card", -15000, "GREENLEAF LANDSCAPING")
		x.CardMember = m
		return x
	}
	for _, tt := range []struct {
		member, want string
	}{{"demo", "SP"}, {"", "WW"}, {"other", "WW"}} {
		if got := e.Property(withMember(tt.member), "WW"); got.Property != tt.want || got.Ambiguous {
			t.Errorf("member %q: got %+v, want %s", tt.member, got, tt.want)
		}
	}
	if _, err := Load([]byte("property_rules:\n  - { match: X, card_member: nobody, property: SP }\n"), exampleCfg(t)); err == nil || !strings.Contains(err.Error(), "unknown card_member") {
		t.Errorf("unknown alias: err = %v", err)
	}
}

func TestPropertyRulesDisagree(t *testing.T) {
	e := load(t, `
property_rules:
  - { match: "PLUMB", property: WW }
  - { match: "ACE PL", property: FK }
`)
	got := e.Property(in("sp-checking", -1, "ACE PLUMBING"), "SP")
	if got.Property != "FK" || got.Ambiguous {
		t.Errorf("longer property rule should win: %+v", got)
	}
	e = load(t, `
property_rules:
  - { match: "ACE PL", property: WW }
  - { regex: "ACE.PL", property: FK }
`)
	if got := e.Property(in("sp-checking", -1, "ACE PLUMBING"), "SP"); !got.Ambiguous {
		t.Errorf("tied property rules disagreeing must be ambiguous: %+v", got)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct{ name, yaml, want string }{
		{"unknown category", `category_rules: [{match: X, category: Groceries}]`, `unknown category "Groceries"`},
		{"due to/from never assigned", `category_rules: [{match: X, category: "Due To/From Other Properties"}]`, "derived"},
		{"match and regex", `category_rules: [{match: X, regex: Y, category: Admin}]`, "not both"},
		{"no pattern", `category_rules: [{category: Admin}]`, "needs match or regex"},
		{"bad regex", `category_rules: [{regex: "(", category: Admin}]`, "invalid regex"},
		{"empty-matching regex", `category_rules: [{regex: ".*", category: Admin}]`, "empty string"},
		{"unknown account", `category_rules: [{match: X, account: nope, category: Admin}]`, `unknown account "nope"`},
		{"bad direction", `category_rules: [{match: X, direction: sideways, category: Admin}]`, "direction"},
		{"min > max", `category_rules: [{match: X, amount: {min: 5, max: 1}, category: Admin}]`, "min is greater"},
		{"bad amount", `category_rules: [{match: X, amount: 1.234, category: Admin}]`, "invalid amount"},
		{"unknown field", `category_rules: [{match: X, categroy: Admin}]`, "categroy"},
		{"duplicate pattern, different categories", "category_rules:\n  - {match: X, category: Admin}\n  - {match: x, category: Utility}", "line 2 and line 3"},
		{"duplicate explicit id", `category_rules: [{id: a, match: X, category: Admin}, {id: a, match: Y, category: Admin}]`, `duplicate id "a"`},
		{"property rule needs property", `property_rules: [{match: X}]`, "needs property or by_amount"},
		{"property and by_amount", `property_rules: [{match: X, property: WW, by_amount: {"-1": FK}}]`, "not both"},
		{"unknown property", `property_rules: [{match: X, by_amount: {"-1": ZZ}}]`, `unknown property "ZZ"`},
		{"category in property rule", `property_rules: [{match: X, property: WW, category: Admin}]`, "belongs in category_rules"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load([]byte(tt.yaml), exampleCfg(t))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestErrorsNameTheLine(t *testing.T) {
	_, err := Load([]byte("category_rules:\n  - {match: A, category: Admin}\n  - {match: B, category: Nope}\n"), nil)
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("err = %v, want line 3", err)
	}
}

func TestEmptyFileIsNoRules(t *testing.T) {
	e, err := Load(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Category(in("a", -1, "X")); got.Decided() {
		t.Error("empty rules decided something")
	}
}

func TestAutoIDsUniqueAndStable(t *testing.T) {
	e := load(t, `
category_rules:
  - { match: "Payment to Chase card", account: sp-checking, category: Payment }
  - { match: "PAYMENT TO CHASE CARD", account: sp-card, category: Payment }
`)
	ids := e.RuleIDs()
	if ids[0] != "payment-to-chase-card" || ids[1] != "payment-to-chase-card#2" {
		t.Errorf("ids = %v", ids)
	}
}

func TestExampleRulesLoad(t *testing.T) {
	if _, err := LoadFile("../../examples/rules.yaml", exampleCfg(t)); err != nil {
		t.Fatal(err)
	}
}

func TestByAmountTolerance(t *testing.T) {
	e := load(t, `
property_rules:
  - match: "GREENLEAF"
    account: shared-card
    by_amount: { "-265.32": FK, "-143.72": WW }
    tolerance: 5%
`)
	tests := []struct {
		name      string
		amount    core.Money
		want      string
		approx    bool
		ambiguous bool
	}{
		{"exact FK", -26532, "FK", false, false},
		{"exact WW", -14372, "WW", false, false},
		{"tax drift up, within 5%", -26790, "FK", true, false},
		{"tax drift down, within 5%", -14100, "WW", true, false},
		{"edge of window (5% of 265.32 = 13.26)", -27858, "FK", true, false},
		{"just outside window", -27859, "WW", false, true},
		{"between the two, outside both", -20000, "WW", false, true},
		{"refund (opposite sign) never matches", 26532, "WW", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.Property(in("shared-card", tt.amount, "GREENLEAF LANDSCAPING"), "WW")
			if got.Ambiguous != tt.ambiguous || (!tt.ambiguous && (got.Property != tt.want || got.Approx != tt.approx)) {
				t.Errorf("got %+v, want %s approx=%v ambiguous=%v", got, tt.want, tt.approx, tt.ambiguous)
			}
			if (got.Approx || got.Ambiguous) && got.Reason == "" {
				t.Error("approximate/ambiguous result without a reason")
			}
		})
	}
}

func TestByAmountAbsoluteTolerance(t *testing.T) {
	e := load(t, `
property_rules:
  - { match: "X", by_amount: { "-100": WW, "-200": FK }, tolerance: "2.50" }
`)
	if got := e.Property(in("shared-card", -10250, "X"), "SP"); got.Property != "WW" || !got.Approx {
		t.Errorf("within $2.50: %+v", got)
	}
	if got := e.Property(in("shared-card", -10251, "X"), "SP"); !got.Ambiguous {
		t.Errorf("outside $2.50 must be ambiguous: %+v", got)
	}
}

func TestToleranceErrors(t *testing.T) {
	tests := []struct{ name, yaml, want string }{
		{"overlapping windows", `property_rules: [{match: X, by_amount: {"-100": WW, "-110": FK}, tolerance: 6%}]`, "overlap"},
		{"tolerance without by_amount", `property_rules: [{match: X, property: WW, tolerance: 5%}]`, "only applies to by_amount"},
		{"bad tolerance", `property_rules: [{match: X, by_amount: {"-1": WW}, tolerance: lots}]`, "positive amount or a percentage"},
		{"absurd percentage", `property_rules: [{match: X, by_amount: {"-1": WW}, tolerance: 80%}]`, "between 0 and 50%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load([]byte(tt.yaml), exampleCfg(t))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
	// Same property on both entries may overlap freely.
	if _, err := Load([]byte(`property_rules: [{match: X, by_amount: {"-100": WW, "-101": WW}, tolerance: 5%}]`), exampleCfg(t)); err != nil {
		t.Errorf("same-property overlap should be fine: %v", err)
	}
}
