package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	code, out, _ = run("a\nc\n2\nn\nnew boiler\na\ns\n", "review", "--quarter", "2026Q1")
	if code != 0 || !strings.Contains(out, "no category yet") || !strings.Contains(out, "saved 1, skipped 1") {
		t.Fatalf("review 1: %d\n%s", code, out)
	}
	// Second session: only the skipped row is left. Pick Operating Supply (11), accept.
	code, out, _ = run("c\n11\na\n", "review", "--quarter", "2026Q1")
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
