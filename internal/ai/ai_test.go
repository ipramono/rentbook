package ai_test

import (
	"bytes"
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
	"github.com/ipramono/rentbook/internal/redact"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

type fake struct {
	calls  []ai.Request
	answer ai.Suggestion
}

func (f *fake) Suggest(_ context.Context, r ai.Request) (ai.Suggestion, error) {
	f.calls = append(f.calls, r)
	return f.answer, nil
}
func (f *fake) Model() string { return "fake-model" }

var cfgRules = `
category_rules:
  - { match: "COSTCO", category: Operating Supply }
  - { regex: "COST.O", category: Meals Expense }
`

// setup stores one sp-card transaction per description (Aug 2026) and categorizes.
func setup(t *testing.T, descs ...string) (*config.Config, *rules.Engine, *memstore.Store, []core.Transaction) {
	t.Helper()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rules.Load([]byte(cfgRules), cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	var txns []core.Transaction
	for i, d := range descs {
		norm := core.NormalizeDescription(d)
		tt := core.Transaction{AccountID: "sp-card", Date: time.Date(2026, 8, 1+i, 0, 0, 0, 0, time.UTC),
			Amount: core.Money(-12345), DescriptionRaw: d, DescriptionNorm: norm, SourceFile: "f.csv", SourceLine: i + 2}
		tt.Key = core.DedupeKey(tt.AccountID, tt.Date, tt.Amount, norm, 1)
		txns = append(txns, tt)
	}
	ctx := context.Background()
	if _, err := st.Import(ctx, store.ImportBatch{}, txns); err != nil {
		t.Fatal(err)
	}
	if _, err := categorize.Run(ctx, cfg, eng, st); err != nil {
		t.Fatal(err)
	}
	return cfg, eng, st, txns
}

func deny(t *testing.T, entries string) *redact.DenyList {
	t.Helper()
	d, err := redact.ParseDenyList(strings.NewReader(entries))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	cfg, eng, st, txns := setup(t,
		"ZEPHYR HOLDINGS 8841",                        // eligible
		"COSTCO WHSE #0412",                           // rule conflict: never sent
		"Zelle payment to QUENTIN PLACEHOLDER LLC 99", // eligible, but blocked by the deny-list
		"MYSTERY SHOP",                                // eligible; owner already decided
	)
	if err := st.SaveDecision(ctx, core.Decision{Key: txns[3].Key, Category: core.Admin, DecidedAt: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := categorize.Run(ctx, cfg, eng, st); err != nil {
		t.Fatal(err)
	}
	f := &fake{answer: ai.Suggestion{Category: "Admin", Confidence: 0.97, Reason: "registered agent"}}
	res, err := ai.Run(ctx, cfg, st, f, deny(t, "Quentin Placeholder\n"), ai.Options{MaxRows: 10})
	if err != nil {
		t.Fatal(err)
	}
	// The deny-listed business name comes from bank data: it is masked and
	// the row is sent, never with the name in it.
	if res.Eligible != 2 || res.Sent != 2 || res.Saved != 2 || res.Blocked != 0 || len(f.calls) != 2 {
		t.Fatalf("result %+v, calls %d", res, len(f.calls))
	}
	masked := false
	for _, c := range f.calls {
		if strings.Contains(strings.ToUpper(c.Description), "QUENTIN") {
			t.Errorf("deny-listed name reached the suggester: %q", c.Description)
		}
		masked = masked || strings.Contains(c.Description, "<PRIVATE>")
	}
	if !masked {
		t.Error("expected the deny-listed name to be masked as <PRIVATE>")
	}
	for _, e := range res.Errors {
		if strings.Contains(strings.ToUpper(e), "QUENTIN") {
			t.Errorf("error message leaks the deny-listed name: %s", e)
		}
	}
	// Saved suggestions apply on the next categorize, and are not re-sent.
	sum, err := categorize.Run(ctx, cfg, eng, st)
	if err != nil {
		t.Fatal(err)
	}
	if sum.AIApplied != 2 {
		t.Errorf("AIApplied = %d, want 2", sum.AIApplied)
	}
	again, _ := ai.Run(ctx, cfg, st, f, deny(t, "Quentin Placeholder\n"), ai.Options{MaxRows: 10})
	if again.Sent != 0 || len(f.calls) != 2 {
		t.Errorf("already-suggested rows must not be re-sent: %+v", again)
	}
}

func TestRunDryRunInvalidAndCap(t *testing.T) {
	ctx := context.Background()
	cfg, _, st, _ := setup(t, "ALPHA SHOP", "BETA SHOP", "GAMMA SHOP")
	f := &fake{answer: ai.Suggestion{Category: "Groceries", Confidence: 1}}

	dry, err := ai.Run(ctx, cfg, st, f, deny(t, ""), ai.Options{MaxRows: 2, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 || dry.Sent != 2 || len(dry.Previews) != 2 || dry.Eligible != 3 {
		t.Errorf("dry run must not call the API and must respect the cap: %+v calls=%d", dry, len(f.calls))
	}
	res, _ := ai.Run(ctx, cfg, st, f, deny(t, ""), ai.Options{MaxRows: 5})
	if res.Invalid != 3 || res.Saved != 0 {
		t.Errorf("answers outside the category list must be discarded: %+v", res)
	}
	if _, err := ai.Run(ctx, cfg, st, f, nil, ai.Options{}); err == nil {
		t.Error("a missing deny-list must be refused")
	}
}

// TestPayloadsCarryNoPersonalData builds the exact request for every fixture
// transaction and checks that nothing identifying survives.
func TestPayloadsCarryNoPersonalData(t *testing.T) {
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	banned := []string{"JANE ROE", "JOHN DOE", "ALEX SAMPLE", "PAT EXAMPLE", "CASEY TESTER", "SAM HELPER", "BOB HANDY",
		"D EMO", "DEMO PARTNERSHIP", "0101", "0202", "0404", "0909", "00303", "sp-checking", "shared-card", "Chase 0101"}
	digits := regexp.MustCompile(`\d{4,}`)
	n := 0
	for _, f := range files {
		data, _ := os.ReadFile(f)
		acct, _ := importer.DetectAccount(cfg, f)
		res, err := importer.Parse(cfg, acct, f, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, tx := range res.Transactions {
			s, err := ai.Marshal(ai.BuildRequest(cfg, tx))
			if err != nil {
				t.Fatal(err)
			}
			n++
			for _, b := range banned {
				if strings.Contains(strings.ToUpper(s), strings.ToUpper(b)) {
					t.Errorf("payload leaks %q: %s", b, s)
				}
			}
			if m := digits.FindString(s); m != "" {
				t.Errorf("payload has a 4+ digit run %q: %s", m, s)
			}
			if strings.Contains(s, tx.Amount.BankString()) && tx.Amount.BankString() != "0" {
				amt := strings.TrimPrefix(tx.Amount.BankString(), "-")
				if strings.Contains(s, `"`+amt) || strings.Contains(s, " "+amt) {
					t.Errorf("payload contains the exact amount %s: %s", amt, s)
				}
			}
		}
	}
	if n < 200 {
		t.Errorf("only %d payloads checked", n)
	}
}

func TestAmountBucket(t *testing.T) {
	for m, want := range map[core.Money]string{-1499: "under $50", 5000: "$50-250", -61200: "$250-1,000", -420000: "$1,000-5,000", 612000: "over $5,000"} {
		if got := ai.AmountBucket(m); got != want {
			t.Errorf("AmountBucket(%d) = %q, want %q", m, got, want)
		}
	}
}
