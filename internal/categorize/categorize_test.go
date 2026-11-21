package categorize

import (
	"slices"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/rules"
)

func setup(t *testing.T) (*config.Config, *rules.Engine) {
	t.Helper()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rules.Load([]byte(`
category_rules:
  - { match: "GREENLEAF", category: Landscaping }
  - { match: "COSTCO", category: Operating Supply }
  - { regex: "COST.O", category: Meals Expense }
property_rules:
  - { match: "GREENLEAF", account: shared-card, by_amount: { "-150": WW, "-120": FK }, tolerance: 5% }
`), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, eng
}

func tx(acct string, amount core.Money, desc string) core.Transaction {
	return core.Transaction{Key: "k", AccountID: acct, Date: time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC),
		Amount: amount, DescriptionRaw: desc, DescriptionNorm: core.NormalizeDescription(desc)}
}

func TestApply(t *testing.T) {
	cfg, eng := setup(t)
	tests := []struct {
		name       string
		t          core.Transaction
		d          *core.Decision
		prop       string
		cat        core.Category
		period     string
		reasons    []string
		propSource string
		catSource  string
	}{
		{"rules decide", tx("shared-card", -12000, "GREENLEAF"), nil, "FK", core.Landscaping, "2026-08", nil, "rule:prop:greenleaf", "rule:greenleaf"},
		{"approximate amount still decides", tx("shared-card", -12300, "GREENLEAF"), nil, "FK", core.Landscaping, "2026-08", nil, "rule:prop:greenleaf", "rule:greenleaf"},
		{"no rule", tx("sp-card", -1, "ZEPHYR"), nil, "SP", "", "2026-08", []string{core.ReasonNoRule}, "default", ""},
		{"conflict", tx("sp-card", -1, "COSTCO WHSE"), nil, "SP", "", "2026-08", []string{core.ReasonRuleConflict}, "default", ""},
		{"ambiguous amount", tx("shared-card", -18500, "GREENLEAF"), nil, "WW", core.Landscaping, "2026-08", []string{core.ReasonPropertyAmbiguous}, "rule:prop:greenleaf", "rule:greenleaf"},
		{"decision resolves everything", tx("shared-card", -18500, "GREENLEAF"),
			&core.Decision{Property: "FK", Category: core.RepairMaintenance, Period: "2026-07", Note: "n"},
			"FK", core.RepairMaintenance, "2026-07", nil, "decision", "decision"},
		{"partial decision: property only, rules keep category", tx("shared-card", -18500, "GREENLEAF"),
			&core.Decision{Property: "WW"}, "WW", core.Landscaping, "2026-08", nil, "decision", "rule:greenleaf"},
		{"partial decision: category only leaves property ambiguity", tx("shared-card", -18500, "GREENLEAF"),
			&core.Decision{Category: core.Landscaping}, "WW", core.Landscaping, "2026-08", []string{core.ReasonPropertyAmbiguous}, "rule:prop:greenleaf", "decision"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Apply(cfg, eng, tt.t, tt.d, nil)
			if got.Property != tt.prop || got.Category != tt.cat || got.Period != tt.period ||
				!slices.Equal(got.ReviewReasons, tt.reasons) || got.PropertySource != tt.propSource || got.CategorySource != tt.catSource {
				t.Errorf("got prop=%s cat=%q period=%s reasons=%v src=%s/%s detail=%q",
					got.Property, got.Category, got.Period, got.ReviewReasons, got.PropertySource, got.CategorySource, got.Detail)
			}
		})
	}
}

func TestApplyClearsStaleResults(t *testing.T) {
	cfg, eng := setup(t)
	old := tx("sp-card", -1, "ZEPHYR")
	old.Category, old.CategorySource, old.Note, old.ReviewReasons = core.Admin, "decision", "stale", nil
	got := Apply(cfg, eng, old, nil, nil)
	if got.Category != "" || got.Note != "" || !got.NeedsReview() {
		t.Errorf("a removed decision must not leave stale results: %+v", got)
	}
}

func TestApplyAISuggestion(t *testing.T) {
	cfg, eng := setup(t)
	unknown := tx("sp-card", -1, "ZEPHYR HOLDINGS")
	high := &core.Suggestion{Category: core.Admin, Confidence: 0.95, Reason: "registered agent fee", Model: "m"}
	low := &core.Suggestion{Category: core.Admin, Confidence: 0.6, Reason: "unsure", Model: "m"}

	got := Apply(cfg, eng, unknown, nil, high)
	if got.Category != core.Admin || got.CategorySource != "ai:m" || got.NeedsReview() {
		t.Errorf("high confidence should apply: %+v", got)
	}
	got = Apply(cfg, eng, unknown, nil, low)
	if got.Category != core.Admin || got.CategorySource != "ai-suggested:m" || !slices.Equal(got.ReviewReasons, []string{core.ReasonAILowConfidence}) {
		t.Errorf("low confidence should pre-fill and send to review: %+v", got)
	}
	// Rules beat AI; a conflict is never resolved by AI; decisions beat everything.
	if got := Apply(cfg, eng, tx("shared-card", -15000, "GREENLEAF"), nil, high); got.Category != core.Landscaping {
		t.Errorf("rule should win over AI: %+v", got)
	}
	if got := Apply(cfg, eng, tx("sp-card", -1, "COSTCO WHSE"), nil, high); got.Category != "" || !slices.Equal(got.ReviewReasons, []string{core.ReasonRuleConflict}) {
		t.Errorf("AI must not resolve a rule conflict: %+v", got)
	}
	if got := Apply(cfg, eng, unknown, &core.Decision{Category: core.Utility}, high); got.Category != core.Utility || got.CategorySource != "decision" {
		t.Errorf("decision should win over AI: %+v", got)
	}
}
