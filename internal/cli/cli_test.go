package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/sqlite"
)

func TestVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"version"}, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.HasPrefix(out.String(), "rentbook ") {
		t.Errorf("output %q", out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"nope"}, nil, &out, &errb); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
}

func TestFixturesGen(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	code := Run([]string{"fixtures", "gen", "--seed", "1", "--config", "../../examples/config.yaml", "--out", dir}, nil, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for _, f := range []string{"golden.csv", "decisions.yaml", "exports/amex00303_2026Q3.csv"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
}

func TestFixturesGenRequiresOut(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"fixtures", "gen"}, nil, &out, &errb); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestImportFixturesTwice(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x", "rentbook.db")
	files, _ := filepath.Glob("../../testdata/fixtures/exports/chase0101_*.csv")
	args := append([]string{"import", "--config", "../../examples/config.yaml", "--db", db}, files...)

	var out, errb bytes.Buffer
	if code := Run(args, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "chase0101_2026Q2.csv -> sp-checking") {
		t.Errorf("output:\n%s", out.String())
	}
	if strings.Contains(out.String(), "warning") {
		t.Errorf("unexpected warnings:\n%s", out.String())
	}

	out.Reset()
	if code := Run(args, nil, &out, &errb); code != 0 {
		t.Fatalf("second run exit %d: %s", code, errb.String())
	}
	if strings.Count(out.String(), " 0 new,") != len(files) {
		t.Errorf("re-import should add nothing:\n%s", out.String())
	}
}

func TestImportBadFileFailsButOthersProceed(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "chase0101_bad.csv")
	if err := os.WriteFile(bad, []byte("Details,Posting Date,Description,Amount,Type,Balance,Check or Slip #\nDEBIT,09/15/2026,X,oops,T,1,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good, _ := filepath.Glob("../../testdata/fixtures/exports/chase0202_2026Q1.csv")
	var out, errb bytes.Buffer
	code := Run(append([]string{"import", "--config", "../../examples/config.yaml", "--db", filepath.Join(dir, "r.db"), bad}, good...), nil, &out, &errb)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "chase0101_bad.csv:2") {
		t.Errorf("stderr should name file:line:\n%s", errb.String())
	}
	if !strings.Contains(out.String(), "chase0202_2026Q1.csv -> sp-card") {
		t.Errorf("good file should still import:\n%s", out.String())
	}
}

func TestRulesCheck(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	var out, errb bytes.Buffer
	if code := Run(append([]string{"import", "--config", "../../examples/config.yaml", "--db", db}, files...), nil, &out, &errb); code != 0 {
		t.Fatalf("import: %s", errb.String())
	}
	out.Reset()
	code := Run([]string{"rules", "check", "--rules", "../../examples/rules.yaml", "--config", "../../examples/config.yaml", "--db", db}, nil, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for _, want := range []string{"rules OK", "every rule matches", "1 transaction(s) hit a rule conflict"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	_ = os.WriteFile(bad, []byte("category_rules:\n  - {match: X, category: Groceries}\n"), 0o600)
	errb.Reset()
	if code := Run([]string{"rules", "check", "--rules", bad, "--config", "../../examples/config.yaml", "--db", db}, nil, &out, &errb); code != 1 {
		t.Errorf("bad rules: exit %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "line 2") {
		t.Errorf("error should name the line:\n%s", errb.String())
	}
}

// TestReviewExportFlow drives the real commands on the fixtures: export is
// refused while rows need review; scripted review answers resolve them; the
// answers survive re-categorization; export then writes sheet-format CSVs.
func TestReviewExportFlow(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", db}
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...) // flags before file names
		code := Run(full, strings.NewReader(stdin), &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	code, out, errs := run("", append([]string{"import"}, files...)...)
	if code != 0 || !strings.Contains(out, "4 need review") {
		t.Fatalf("import: %d\n%s\n%s", code, out, errs)
	}

	outDir := filepath.Join(dir, "out")
	if code, _, errs := run("", "export", "--quarter", "2026Q1", "--out", outDir); code != 1 || !strings.Contains(errs, "2 row(s) in 2026Q1 still need review") {
		t.Fatalf("export should be refused: %d %s", code, errs)
	}

	// Row 1 (paper check, no rule): try accept without category, pick Capital
	// Expenditure (2), add a note, accept. Row 2 (rule conflict): skip.
	// After accepting a correction, review proposes a rule: answer n (this row only).
	code, out, _ = run("a\nc\n2\nn\nnew boiler\na\nn\ns\n", "review", "--quarter", "2026Q1")
	if code != 0 || !strings.Contains(out, "no category yet") || !strings.Contains(out, "saved 1, skipped 1") {
		t.Fatalf("review 1: %d\n%s", code, out)
	}
	// Second session: only the skipped row is left. Pick Operating Supply (11), accept.
	code, out, _ = run("c\n11\na\nn\n", "review", "--quarter", "2026Q1")
	if code != 0 || !strings.Contains(out, "[1/1]") || !strings.Contains(out, "rule_conflict") || !strings.Contains(out, "saved 1, skipped 0") {
		t.Fatalf("review 2: %d\n%s", code, out)
	}
	// Decisions survive a full re-run of the rules.
	if code, out, _ := run("", "categorize"); code != 0 || !strings.Contains(out, "2 need review") {
		t.Fatalf("categorize after review should leave only the 2 Q3 rows: %s", out)
	}
	if _, out, _ := run("", "review", "--quarter", "2026Q1"); !strings.Contains(out, "nothing to review in 2026Q1") {
		t.Fatalf("Q1 should be clear: %s", out)
	}

	code, out, errs = run("", "export", "--quarter", "2026Q1", "--out", outDir)
	if code != 0 || !strings.Contains(out, "FK (partial: PM-managed)") {
		t.Fatalf("export: %d\n%s\n%s", code, out, errs)
	}
	ledger, err := os.ReadFile(filepath.Join(outDir, "SP-2026Q1.ledger.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ledger), "03/03/2026,CHECK 1043,-$500.00,FALSE,new boiler,Chase 0101,Capital Expenditure\n") {
		t.Errorf("reviewed check row missing or misformatted in:\n%s", ledger)
	}
	if strings.HasPrefix(string(ledger), "Date,") {
		t.Error("ledger must be paste-ready rows without a header")
	}
	if !strings.Contains(string(ledger), ",TRUE,,Chase 0101,Payment\n") {
		t.Error("card payment should be exported with Ignore=TRUE")
	}
	totals, _ := os.ReadFile(filepath.Join(outDir, "FK-2026Q1.totals.csv"))
	if !strings.HasPrefix(string(totals), "Category,Total\nAdmin,-$15.00\n") || !strings.Contains(string(totals), "Utility,$0.00") {
		t.Errorf("FK totals:\n%s", totals)
	}
}

// TestCompareFlow builds fake sheet tabs from the tool's own export, plants
// three "manual mistakes", and checks compare finds exactly those and that
// verdicts in explanations.yaml clear them.
func TestCompareFlow(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", db}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, nil, &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if code, _, errs := run(append([]string{"import"}, files...)...); code != 0 {
		t.Fatal(errs)
	}
	exp := filepath.Join(dir, "export")
	if code, _, errs := run("export", "--quarter", "2026Q2", "--out", exp); code != 0 { // Q2 needs no review
		t.Fatal(errs)
	}
	sheetDir := filepath.Join(dir, "sheet")
	_ = os.MkdirAll(sheetDir, 0o700)
	preamble := "Source: ,x,,,,,,\nPeriod,Apr - Jun,,,,,,\n,,,,,,,\nMonthly,Date,Description,Amount,Ignore,Notes,Source, Category \n"
	moved := false
	for _, p := range []string{"SP", "WW", "FK"} {
		data, _ := os.ReadFile(filepath.Join(exp, p+"-2026Q2.ledger.csv"))
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		var b strings.Builder
		b.WriteString(preamble)
		for i, l := range lines {
			if l == "" {
				continue
			}
			if p == "SP" && i == 0 {
				continue // mistake 1: a row missing from the sheet
			}
			if p == "SP" && i == 1 {
				l = strings.Replace(l, ",Income", ",Admin", 1) // mistake 2: wrong category
			}
			if p == "WW" && strings.Contains(l, "SPINCYCLE LAUNDRY") && !moved {
				moved = true
				continue // mistake 3: a WW row booked on the wrong tab...
			}
			b.WriteString("," + l + "\n")
		}
		if p == "SP" { // ...it sits on SP's tab instead
			ww, _ := os.ReadFile(filepath.Join(exp, "WW-2026Q2.ledger.csv"))
			for _, l := range strings.Split(string(ww), "\n") {
				if strings.Contains(l, "SPINCYCLE LAUNDRY") {
					b.WriteString("," + l + "\n")
					break
				}
			}
		}
		b.WriteString(",,,,FALSE,,,NOT FOUND / ERROR\n")
		_ = os.WriteFile(filepath.Join(sheetDir, p+".csv"), []byte(b.String()), 0o600)
	}

	report := filepath.Join(dir, "backtest")
	code, out, errs := run("compare", "--quarter", "2026Q2", "--sheet", sheetDir, "--out", report)
	if code != 0 {
		t.Fatalf("compare: %s", errs)
	}
	for _, want := range []string{"only_in_tool   1", "category       1", "property       1", "unexplained: 3, open tool bugs: 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	md, _ := os.ReadFile(filepath.Join(report, "compare.md"))
	if !strings.Contains(string(md), "## Different property (tab) (1)") || !strings.Contains(string(md), "## Category totals") {
		t.Errorf("report:\n%s", md)
	}

	// Record verdicts for every diff id in compare.csv; unexplained drops to 0.
	cs, _ := os.ReadFile(filepath.Join(report, "compare.csv"))
	var ex strings.Builder
	for _, l := range strings.Split(string(cs), "\n")[1:] {
		if id, _, ok := strings.Cut(l, ","); ok {
			ex.WriteString(id + ": { verdict: sheet_mistake, note: planted }\n")
		}
	}
	_ = os.WriteFile(filepath.Join(report, "explanations.yaml"), []byte(ex.String()), 0o600)
	if _, out, _ := run("compare", "--quarter", "2026Q2", "--sheet", sheetDir, "--out", report); !strings.Contains(out, "unexplained: 0") {
		t.Errorf("after verdicts:\n%s", out)
	}
	_ = os.WriteFile(filepath.Join(report, "explanations.yaml"), []byte("abc: { verdict: maybe }\n"), 0o600)
	if code, _, errs := run("compare", "--quarter", "2026Q2", "--sheet", sheetDir, "--out", report); code != 1 || !strings.Contains(errs, "verdict must be") {
		t.Errorf("bad verdict should fail: %d %s", code, errs)
	}
}

func TestStatus(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", db}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*_2026Q[12].csv") // Q3 exports deliberately left out
	var out, errb bytes.Buffer
	if code := Run(append(append([]string{"import"}, common...), files...), nil, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	out.Reset()
	if code := Run(append([]string{"status", "--quarter", "2026Q1"}, common...), nil, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	for _, want := range []string{"2026Q1 (open):", "needs review:        2 (no_rule 1, rule_conflict 1)", "imported data per account:", "sp-checking"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	out.Reset()
	Run(append([]string{"status", "--quarter", "2026Q3"}, common...), nil, &out, &errb)
	if !strings.Contains(out.String(), "Amex 00303     <- no transactions imported for this quarter") || !strings.Contains(out.String(), "export ends early") {
		t.Errorf("Q3 with no Q3 exports should warn about incomplete data:\n%s", out.String())
	}
}

// TestReviewAddsRule accepts a proposed rule during review and checks the
// rules file gains it and the pipeline re-runs with it.
func TestReviewAddsRule(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	rulesPath := filepath.Join(dir, "rules.yaml")
	orig, _ := os.ReadFile("../../examples/rules.yaml")
	_ = os.WriteFile(rulesPath, orig, 0o600)
	common := []string{"--config", "../../examples/config.yaml", "--rules", rulesPath, "--db", db}
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, strings.NewReader(stdin), &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if code, _, errs := run("", append([]string{"import"}, files...)...); code != 0 {
		t.Fatal(errs)
	}
	// 2026Q3 queue (by date): unknown vendor ZEPHYR (Aug 21), then the
	// ambiguous landscaping amount (Aug 22). ZEPHYR: pick Admin (1), accept,
	// add the proposed rule. Then quit.
	code, out, errs := run("c\n1\na\ny\nq\n", "review", "--quarter", "2026Q3")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	for _, want := range []string{`propose category rule: { match: "ZEPHYR HOLDINGS", category: "Admin" }`, "added.", "1 rule(s) added", "3 need review (no_rule: 1, property_ambiguous: 1, rule_conflict: 1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	data, _ := os.ReadFile(rulesPath)
	if !strings.Contains(string(data), `{ match: "ZEPHYR HOLDINGS", category: "Admin" }   # added by review `) {
		t.Errorf("rule not written:\n%s", data)
	}
	var rc, rcErr bytes.Buffer
	if code := Run(append([]string{"rules", "check"}, common...), nil, &rc, &rcErr); code != 0 || !strings.Contains(rc.String(), "rules OK") {
		t.Errorf("rules file should still be valid: %s %s", rc.String(), rcErr.String())
	}
}

type fakeSuggester struct{ calls int }

func (f *fakeSuggester) Suggest(context.Context, ai.Request) (ai.Suggestion, error) {
	f.calls++
	return ai.Suggestion{Category: "Admin", Confidence: 0.95, Reason: "looks like a registration fee"}, nil
}
func (f *fakeSuggester) Model() string { return "fake" }

func TestSuggest(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	cfgOn := filepath.Join(dir, "config.yaml")
	orig, _ := os.ReadFile("../../examples/config.yaml")
	_ = os.WriteFile(cfgOn, []byte(strings.Replace(string(orig), "ai:\n  enabled: false", "ai:\n  enabled: true", 1)), 0o600)
	denyDir := filepath.Join(dir, "priv")
	_ = os.MkdirAll(denyDir, 0o700)
	_ = os.WriteFile(filepath.Join(denyDir, "denylist.txt"), []byte("Zanzibar Fakename\n"), 0o600)

	f := &fakeSuggester{}
	old := newSuggester
	newSuggester = func(string, bool) ai.Suggester { return f }
	defer func() { newSuggester = old }()

	run := func(cfg string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		common := []string{"--config", cfg, "--rules", "../../examples/rules.yaml", "--db", db}
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, nil, &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if code, _, errs := run("../../examples/config.yaml", append([]string{"import"}, files...)...); code != 0 {
		t.Fatal(errs)
	}
	// Off by default: refused without --dry-run.
	if code, _, errs := run("../../examples/config.yaml", "suggest", "--denylist-dir", denyDir); code != 1 || !strings.Contains(errs, "AI step is off") {
		t.Errorf("should refuse when disabled: %d %s", code, errs)
	}
	// Dry run works while disabled and sends nothing.
	code, out, _ := run("../../examples/config.yaml", "suggest", "--dry-run", "--denylist-dir", denyDir)
	if code != 0 || f.calls != 0 || !strings.Contains(out, `"description":"ZEPHYR HOLDINGS <NUM>"`) || !strings.Contains(out, `"description":"CHECK <NUM>"`) {
		t.Errorf("dry run: %d calls=%d\n%s", code, f.calls, out)
	}
	// Missing deny-list: refused even when enabled.
	if code, _, errs := run(cfgOn, "suggest", "--denylist-dir", filepath.Join(dir, "nope")); code != 1 || !strings.Contains(errs, "refusing to run without a deny-list") {
		t.Errorf("missing deny-list: %d %s", code, errs)
	}
	// Enabled: two no-rule rows (unknown vendor, paper check) go to the fake and get applied.
	code, out, errs := run(cfgOn, "suggest", "--denylist-dir", denyDir)
	if code != 0 || f.calls != 2 || !strings.Contains(out, "2 applied by AI") {
		t.Errorf("suggest: %d calls=%d\n%s\n%s", code, f.calls, out, errs)
	}
	_, out, _ = run(cfgOn, "status", "--quarter", "2026Q3")
	if !strings.Contains(out, "AI-categorized:      1") {
		t.Errorf("status should count AI rows:\n%s", out)
	}
}

func TestAutoDenylist(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "priv")
	_ = os.MkdirAll(priv, 0o700)
	_ = os.WriteFile(filepath.Join(priv, "denylist.txt"), []byte("Jane Roe\n"), 0o600)
	_ = os.WriteFile(filepath.Join(priv, "denylist.allow.txt"), []byte("Property A\n"), 0o600)
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", filepath.Join(dir, "r.db")}
	run := func(args ...string) string {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...)
		if code := Run(full, nil, &out, &errb); code != 0 {
			t.Fatalf("%v: %s", args, errb.String())
		}
		return out.String()
	}
	// SP's checking first: its people (and the partnership) become entries.
	sp, _ := filepath.Glob("../../testdata/fixtures/exports/chase0101_*.csv")
	out := run(append([]string{"import", "--denylist-dir", priv}, sp...)...)
	if !strings.Contains(out, "automatic entries") || strings.Contains(out, "(0 new)") {
		t.Fatalf("first import should add entries:\n%s", out)
	}
	auto, _ := os.ReadFile(filepath.Join(priv, "denylist.auto.txt"))
	a := string(auto)
	for _, want := range []string{"JOHN DOE", "SAM HELPER", "DEMO PARTNERSHIP", "0101", "# --- zelle counterparty"} {
		if !strings.Contains(a, want) {
			t.Errorf("auto list missing %q:\n%s", want, a)
		}
	}
	for _, not := range []string{"JANE ROE", "PROPERTY A"} { // in the manual list / allowed
		if strings.Contains(a, "\n"+not+"\n") {
			t.Errorf("auto list should not repeat %q", not)
		}
	}
	// Re-importing the same data adds nothing new.
	if out := run(append([]string{"import", "--denylist-dir", priv}, sp...)...); !strings.Contains(out, "(0 new)") {
		t.Errorf("re-import should add 0 new entries:\n%s", out)
	}
	// The other accounts bring new people (WW's tenants, the handyman): added automatically.
	rest, _ := filepath.Glob("../../testdata/fixtures/exports/chase0[49]0[49]_*.csv")
	if out := run(append([]string{"import", "--denylist-dir", priv}, rest...)...); strings.Contains(out, "(0 new)") {
		t.Errorf("new people should be added automatically:\n%s", out)
	}
	if out := run("denylist", "--dir", priv); !strings.Contains(out, "BOB HANDY") || !strings.Contains(out, "(0 new)") {
		t.Errorf("denylist command:\n%s", out)
	}
}

func TestReconcile(t *testing.T) {
	dir := t.TempDir()
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", filepath.Join(dir, "r.db")}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	var out, errb bytes.Buffer
	if code := Run(append(append([]string{"import"}, common...), files...), nil, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	out.Reset()
	if code := Run(append([]string{"reconcile", "--quarter", "2026Q3", "--out", filepath.Join(dir, "out")}, common...), nil, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	s := out.String()
	for _, want := range []string{
		"paid from an account not set up to pay that card: 1", // SP paid WW's July share
		"paid by Chase 0101",
		"card payments with no matching checking payment: 0",
		"checking payments with no matching card payment: 0",
		"SP / WW: opening settled, closing WW owes SP $988.56", // SP paid WW's July share (no owner decisions here)
		"WW / FK: opening settled, closing FK owes WW $120.00",
		"SP / FK: opening SP owes FK $400.00",             // Q1 transfer, still open
		"Amex 00303  FK: $140.00 unpaid since 08/08/2026", // quarter-end lag, not a debt
		"transfers with no matching other side: 0",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
}

// TestCloseAnnualLateItems: close is refused while rows need review; after
// closing 2025Q4, a Jan 2026 charge decided to belong to Dec 2025 shows up
// as a late item in the 2026Q1 export; the annual summary has every
// category with zeros and no formulas.
func TestCloseAnnualLateItems(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", db}
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, strings.NewReader(stdin), &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if code, _, errs := run("", append([]string{"import"}, files...)...); code != 0 {
		t.Fatal(errs)
	}
	if code, _, errs := run("", "close", "--quarter", "2026Q1"); code != 1 || !strings.Contains(errs, "still need review") {
		t.Errorf("close should be refused while rows need review: %d %s", code, errs)
	}
	if code, out, errs := run("", "close", "--quarter", "2025Q4"); code != 0 || !strings.Contains(out, "closed 2025Q4") {
		t.Fatalf("close 2025Q4: %d %s %s", code, out, errs)
	}
	if _, out, _ := run("", "close", "--quarter", "2025Q4"); !strings.Contains(out, "already closed") {
		t.Errorf("second close: %s", out)
	}
	// Resolve the two Q1 review rows (paper check, rule tie), then move the
	// Jan 6 utility bill to Dec 2025 the way review's "m" action would.
	if code, _, errs := run("c\n2\na\nn\nc\n11\na\nn\n", "review", "--quarter", "2026Q1"); code != 0 {
		t.Fatal(errs)
	}
	setPeriod(t, db, "2026-01-06", -41022, "2025-12")
	if code, out, errs := run("", "categorize"); code != 0 {
		t.Fatalf("%s %s", out, errs)
	}
	outDir := filepath.Join(dir, "out")
	code, out, errs := run("", "export", "--quarter", "2026Q1", "--out", outDir)
	if code != 0 || !strings.Contains(out, "1 late item(s) belong to closed quarter(s)") {
		t.Fatalf("export: %d\n%s\n%s", code, out, errs)
	}
	late, _ := os.ReadFile(filepath.Join(outDir, "late-items.csv"))
	if !strings.Contains(string(late), "2025Q4,SP,01/06/2026,CITY LIGHT & POWER,-$410.22,Utility,Ink 0202") {
		t.Errorf("late-items.csv:\n%s", late)
	}
	if _, out, _ := run("", "status", "--quarter", "2025Q4"); !strings.Contains(out, "2025Q4 (closed ") {
		t.Errorf("status should show closed:\n%s", out)
	}

	var ab, ae bytes.Buffer
	code = Run(append([]string{"report", "annual", "--year", "2026", "--out", outDir}, common...), nil, &ab, &ae)
	out, errs = ab.String(), ae.String()
	if code != 0 || !strings.Contains(out, "2026Q3 has 2 row(s) still needing review") {
		t.Fatalf("annual: %d\n%s\n%s", code, out, errs)
	}
	annual, _ := os.ReadFile(filepath.Join(outDir, "annual-2026.csv"))
	a := string(annual)
	for _, want := range []string{"Property,Category,Q1,Q2,Q3,Q4,Total\n", "FK (partial: PM-managed),Cleaning and Janitorial Services,$0.00,$0.00,$0.00,$0.00,$0.00\n", "SP,Net,"} {
		if !strings.Contains(a, want) {
			t.Errorf("annual missing %q", want)
		}
	}
	if strings.Contains(a, "#") || strings.Contains(a, "=") {
		t.Error("annual summary must have no formulas or errors")
	}
	if n := strings.Count(a, "\n"); n != 1+3*(14+1) {
		t.Errorf("annual has %d lines, want %d (header + 3 properties x (14 categories + net))", n, 1+3*15)
	}
}

// setPeriod records an owner decision moving one row (found by date and
// amount) to another accounting month, as review's "m" action would.
func setPeriod(t *testing.T, db, date string, amount core.Money, period string) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	all, _ := st.Transactions(ctx, store.Filter{})
	for _, x := range all {
		if x.Date.Format("2006-01-02") == date && x.Amount == amount {
			d := core.Decision{Key: x.Key, Period: period, DecidedAt: time.Unix(0, 0)}
			if err := st.SaveDecision(ctx, d); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no row on %s for %d", date, amount)
}

// TestBooksStartAndTrim: rows before books_start are skipped on import and
// removed (with their decisions) by trim --yes; a dry run removes nothing.
func TestBooksStartAndTrim(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	base, _ := os.ReadFile("../../examples/config.yaml")
	noStart := filepath.Join(dir, "a.yaml")
	withStart := filepath.Join(dir, "b.yaml")
	_ = os.WriteFile(noStart, base, 0o600)
	_ = os.WriteFile(withStart, append([]byte("books_start: 2026-04-01\n"), base...), 0o600)
	run := func(cfg string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		common := []string{"--config", cfg, "--rules", "../../examples/rules.yaml", "--db", db}
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, nil, &out, &errb)
		return code, out.String(), errb.String()
	}
	q1, _ := filepath.Glob("../../testdata/fixtures/exports/chase0101_2026Q*.csv")
	if code, _, errs := run(noStart, append([]string{"import"}, q1...)...); code != 0 {
		t.Fatal(errs)
	}
	if code, _, errs := run(noStart, "trim"); code != 1 || !strings.Contains(errs, "no books_start") {
		t.Errorf("trim without books_start: %d %s", code, errs)
	}
	code, out, _ := run(withStart, "trim")
	if code != 0 || !strings.Contains(out, "dated before the books start (04/01/2026)") || !strings.Contains(out, "nothing removed") {
		t.Fatalf("dry run: %d\n%s", code, out)
	}
	code, out, _ = run(withStart, "trim", "--yes")
	if code != 0 || !strings.Contains(out, "removed 23 transactions") { // sp-checking rows before April
		t.Fatalf("trim --yes: %d\n%s", code, out)
	}
	if _, out, _ := run(withStart, "trim"); !strings.Contains(out, "0 of ") {
		t.Errorf("after trim:\n%s", out)
	}
	// Re-importing the full history skips what is before the start.
	_, out, _ = run(withStart, append([]string{"import"}, q1...)...)
	// The Q1 export runs into early April: 3 of its rows are after the start.
	if !strings.Contains(out, "chase0101_2026Q1.csv -> sp-checking: 26 read, 0 new, 3 already present, 23 before the books start (skipped)") {
		t.Errorf("re-import should skip pre-start rows:\n%s", out)
	}
}

// TestAdoptSheet: a hand-made quarter's answers become owner decisions:
// open rows are resolved, a disagreement is won by the sheet (including a
// row moved to another tab, i.e. another property), Due To/From is never
// assigned, and nothing is saved without --yes.
func TestAdoptSheet(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "r.db")
	common := []string{"--config", "../../examples/config.yaml", "--rules", "../../examples/rules.yaml", "--db", db}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		full := append(append([]string{args[0]}, common...), args[1:]...)
		code := Run(full, nil, &out, &errb)
		return code, out.String(), errb.String()
	}
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	if code, _, errs := run(append([]string{"import"}, files...)...); code != 0 {
		t.Fatal(errs)
	}
	// Build the "hand-made" Q1 tabs from a forced export, then fill in what
	// the owner decided by hand.
	exp := filepath.Join(dir, "exp")
	if code, _, errs := run("export", "--quarter", "2026Q1", "--out", exp, "--force"); code != 0 {
		t.Fatal(errs)
	}
	sheetDir := filepath.Join(dir, "sheet")
	_ = os.MkdirAll(sheetDir, 0o700)
	pre := "Source: ,x\nPeriod,Jan - Mar\n,\nMonthly,Date,Description,Amount,Ignore,Notes,Source, Category \n"
	var spare string
	for _, p := range []string{"SP", "WW", "FK"} {
		data, _ := os.ReadFile(filepath.Join(exp, p+"-2026Q1.ledger.csv"))
		var b strings.Builder
		b.WriteString(pre)
		for _, l := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			switch {
			case l == "":
				continue
			case strings.Contains(l, "CHECK 1043"): // open row: owner's answer in the sheet
				l = strings.Replace(l, ",,Chase 0101,", ",new boiler,Chase 0101,", 1) + "Capital Expenditure"
			case strings.Contains(l, "COSTCO WHSE"): // open row (rule tie)
				l += "Operating Supply"
			case p == "SP" && strings.Contains(l, "LEDGERLY") && spare == "": // disagreement: moved to WW's tab
				spare = l
				continue
			}
			b.WriteString("," + l + "\n")
		}
		if p == "WW" && spare != "" {
			b.WriteString("," + strings.Replace(spare, ",Admin", ",Repair & Maintenance", 1) + "\n")
		}
		_ = os.WriteFile(filepath.Join(sheetDir, p+".csv"), []byte(b.String()), 0o600)
	}

	code, out, errs := run("adopt-sheet", "--quarter", "2026Q1", "--sheet", sheetDir)
	if code != 0 {
		t.Fatalf("preview: %s", errs)
	}
	for _, want := range []string{"waiting for review: take the sheet's answer (2)", "rules decided otherwise: the sheet wins (1)", "preview only: 3 decision(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("preview missing %q:\n%s", want, out)
		}
	}
	if _, st, _ := run("status", "--quarter", "2026Q1"); !strings.Contains(st, "needs review:        2") {
		t.Errorf("preview must not change anything:\n%s", st)
	}

	code, out, errs = run("adopt-sheet", "--quarter", "2026Q1", "--sheet", sheetDir, "--yes")
	if code != 0 || !strings.Contains(out, "saved 3 decision(s) from the sheet") {
		t.Fatalf("adopt: %d\n%s\n%s", code, out, errs)
	}
	if _, st, _ := run("status", "--quarter", "2026Q1"); !strings.Contains(st, "needs review:        0") {
		t.Errorf("Q1 should have nothing left to review:\n%s", st)
	}
	// Adopting again changes nothing: everything now agrees.
	_, out, _ = run("adopt-sheet", "--quarter", "2026Q1", "--sheet", sheetDir)
	if !strings.Contains(out, "preview only: 0 decision(s)") {
		t.Errorf("second run should have nothing to adopt:\n%s", out)
	}
	// The moved row is now WW's expense paid from SP's card.
	_, _, _ = run("export", "--quarter", "2026Q1", "--out", exp)
	ww, _ := os.ReadFile(filepath.Join(exp, "WW-2026Q1.ledger.csv"))
	if !strings.Contains(string(ww), "LEDGERLY") || !strings.Contains(string(ww), "Charged on Ink 0202 (SP)") {
		t.Errorf("moved row should be on WW's ledger with a cross-property note:\n%s", ww)
	}
}
