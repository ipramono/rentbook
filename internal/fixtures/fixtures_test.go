package fixtures

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

func loadCfg(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func generate(t *testing.T, seed uint64) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := Generate(loadCfg(t), seed, dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readCSV(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	recs, err := r.ReadAll()
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return recs
}

type golden struct {
	file, txnID, account, property, category, ignore, period, review, reason, decision, tag string
	line, phase                                                                             int
}

func readGolden(t *testing.T, dir string) []golden {
	t.Helper()
	recs := readCSV(t, filepath.Join(dir, "golden.csv"))
	if !slices.Equal(recs[0], GoldenHeader) {
		t.Fatalf("golden header = %v", recs[0])
	}
	var out []golden
	for _, r := range recs[1:] {
		line, _ := strconv.Atoi(r[1])
		phase, _ := strconv.Atoi(r[11])
		out = append(out, golden{file: r[0], line: line, txnID: r[2], account: r[3], property: r[4], category: r[5],
			ignore: r[6], period: r[7], review: r[8], reason: r[9], decision: r[10], phase: phase, tag: r[12]})
	}
	return out
}

func TestDeterministic(t *testing.T) {
	a, b := generate(t, 1), generate(t, 1)
	err := filepath.Walk(a, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(a, p)
		x, _ := os.ReadFile(p)
		y, err := os.ReadFile(filepath.Join(b, rel))
		if err != nil {
			t.Errorf("%s missing in second run", rel)
			return nil
		}
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs with the same seed", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := generate(t, 2)
	x, _ := os.ReadFile(filepath.Join(a, "golden.csv"))
	y, _ := os.ReadFile(filepath.Join(c, "golden.csv"))
	if bytes.Equal(x, y) {
		t.Error("different seeds produced identical golden.csv")
	}
}

func TestGoldenCoversEveryExportLine(t *testing.T) {
	dir := generate(t, 1)
	byFile := map[string]map[int]golden{}
	for _, g := range readGolden(t, dir) {
		if byFile[g.file] == nil {
			byFile[g.file] = map[int]golden{}
		}
		if _, dup := byFile[g.file][g.line]; dup {
			t.Errorf("duplicate golden row %s:%d", g.file, g.line)
		}
		byFile[g.file][g.line] = g
	}
	files, _ := filepath.Glob(filepath.Join(dir, "exports", "*.csv"))
	if len(files) != len(acctSpecs)*len(windows) {
		t.Fatalf("export files = %d, want %d", len(files), len(acctSpecs)*len(windows))
	}
	for _, f := range files {
		rel := "exports/" + filepath.Base(f)
		recs := readCSV(t, f)
		for i := range recs[1:] {
			if _, ok := byFile[rel][i+2]; !ok {
				t.Errorf("%s:%d has no golden label", rel, i+2)
			}
		}
		if got := len(byFile[rel]); got != len(recs)-1 {
			t.Errorf("%s: %d golden rows for %d data rows", rel, got, len(recs)-1)
		}
	}
}

func TestHeadersMatchRealFormats(t *testing.T) {
	dir := generate(t, 1)
	want := map[string][]string{
		"chase0101": headerChaseChecking,
		"chase0202": headerChaseCard,
		"chase0404": headerChaseCheckingNoCheck,
		"chase0909": headerChaseChecking,
		"amex00303": headerAmex,
	}
	files, _ := filepath.Glob(filepath.Join(dir, "exports", "*.csv"))
	for _, f := range files {
		prefix, _, _ := strings.Cut(filepath.Base(f), "_")
		if got := readCSV(t, f)[0]; !slices.Equal(got, want[prefix]) {
			t.Errorf("%s header = %v, want %v", filepath.Base(f), got, want[prefix])
		}
	}
}

func TestEveryHardCaseHasAGoldenRow(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range readGolden(t, generate(t, 1)) {
		seen[g.tag] = true
	}
	for _, c := range RowCases {
		if !seen[c] {
			t.Errorf("hard case %q has no golden row", c)
		}
	}
}

func TestStructuralCases(t *testing.T) {
	dir := generate(t, 1)
	gs := readGolden(t, dir)

	// Overlapping exports: some transactions appear in two files with the same id.
	files := map[string]map[string]bool{}
	for _, g := range gs {
		if files[g.txnID] == nil {
			files[g.txnID] = map[string]bool{}
		}
		files[g.txnID][g.file] = true
	}
	overlaps := 0
	for _, fs := range files {
		if len(fs) > 1 {
			overlaps++
		}
	}
	if overlaps == 0 {
		t.Error("no transaction appears in two overlapping exports")
	}

	// Identical same-day charges: two distinct ids within one file.
	twins := map[string]map[string]bool{}
	for _, g := range gs {
		if g.tag == CaseIdenticalSameDay {
			if twins[g.file] == nil {
				twins[g.file] = map[string]bool{}
			}
			twins[g.file][g.txnID] = true
		}
	}
	ok := false
	for _, ids := range twins {
		if len(ids) >= 2 {
			ok = true
		}
	}
	if !ok {
		t.Error("identical same-day charges are not two distinct transactions in one file")
	}

	// Empty property-quarter: no FK activity in 2026 Q2.
	for _, g := range gs {
		if g.property == "FK" && g.period >= "2026-04" && g.period <= "2026-06" {
			t.Errorf("FK has a Q2 row (%s:%d) but Q2 must be empty", g.file, g.line)
		}
	}

	// Unpadded checking dates exist alongside padded ones.
	recs := readCSV(t, filepath.Join(dir, "exports", "chase0909_2026Q3.csv"))
	if !strings.HasPrefix(recs[1][1], "9/") {
		t.Errorf("fk-checking dates should be unpadded, got %q", recs[1][1])
	}
}

func TestGoldenValues(t *testing.T) {
	cfg := loadCfg(t)
	props := map[string]bool{}
	for _, p := range cfg.Properties {
		props[p.Code] = true
	}
	for _, g := range readGolden(t, generate(t, 1)) {
		cat := core.Category(g.category)
		if !cat.Valid() {
			t.Errorf("%s:%d: invalid category %q", g.file, g.line, g.category)
		}
		if want := strings.ToUpper(strconv.FormatBool(cat.Ignored())); g.ignore != want {
			t.Errorf("%s:%d: ignore %s, want %s", g.file, g.line, g.ignore, want)
		}
		if !props[g.property] {
			t.Errorf("%s:%d: unknown property %q", g.file, g.line, g.property)
		}
		if (g.review == "true") != (g.reason != "") {
			t.Errorf("%s:%d: expected_review/review_reason disagree", g.file, g.line)
		}
	}
}

// The checking Balance column must be internally consistent (newest first).
func TestCheckingBalancesContinuous(t *testing.T) {
	dir := generate(t, 1)
	for _, s := range acctSpecs {
		if s.format != "chase_checking" {
			continue
		}
		for _, w := range windows {
			recs := readCSV(t, filepath.Join(dir, "exports", s.filePrefix+"_"+w.name+".csv"))
			for i := 1; i+1 < len(recs); i++ {
				newer, older := recs[i], recs[i+1]
				if cents(t, older[5])+cents(t, newer[3]) != cents(t, newer[5]) {
					t.Errorf("%s_%s line %d: balance %s + amount %s != %s", s.filePrefix, w.name, i+1, older[5], newer[3], newer[5])
				}
			}
		}
	}
}

func cents(t *testing.T, s string) int64 {
	t.Helper()
	whole, frac, _ := strings.Cut(s, ".")
	neg := strings.HasPrefix(whole, "-")
	w, err := strconv.ParseInt(strings.TrimPrefix(whole, "-"), 10, 64)
	if err != nil {
		t.Fatalf("bad amount %q", s)
	}
	frac = (frac + "00")[:2]
	f, _ := strconv.ParseInt(frac, 10, 64)
	c := w*100 + f
	if neg {
		c = -c
	}
	return c
}

func TestDecisionsReferenceRealRows(t *testing.T) {
	dir := generate(t, 1)
	data, err := os.ReadFile(filepath.Join(dir, "decisions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, g := range readGolden(t, dir) {
		if g.decision == "true" && !strings.Contains(string(data), "txn_id: "+g.txnID) {
			t.Errorf("decision for %s missing from decisions.yaml", g.txnID)
		}
		if g.decision == "true" {
			want++
		}
	}
	if want == 0 {
		t.Error("no rows need owner decisions")
	}
}

func TestAccountsMatchConfig(t *testing.T) {
	cfg := loadCfg(t)
	cfg.Accounts[0].FilenameGlobs = []string{"nothing_*.csv"}
	if _, err := Generate(cfg, 1, t.TempDir()); err == nil {
		t.Error("expected an error when config globs don't match generated file names")
	}
}
