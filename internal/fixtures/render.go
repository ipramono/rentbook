package fixtures

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Headers exactly as the banks export them (SPEC.md §4).
var (
	headerChaseChecking        = []string{"Details", "Posting Date", "Description", "Amount", "Type", "Balance", "Check or Slip #"}
	headerChaseCheckingNoCheck = []string{"Details", "Posting Date", "Description", "Amount", "Type", "Balance"}
	headerChaseCard            = []string{"Card", "Transaction Date", "Post Date", "Description", "Category", "Type", "Amount", "Memo"}
	headerAmex                 = []string{"Date", "Receipt", "Description", "Card Member", "Account #", "Amount"}
)

// GoldenHeader is the header of golden.csv.
var GoldenHeader = []string{
	"file", "line", "txn_id", "account", "property", "category", "ignore", "period",
	"expected_review", "review_reason", "via_decision", "phase", "case",
}

// Result summarizes a generation run.
type Result struct {
	Files  []string // relative to the output dir, sorted
	Rows   int      // data rows across all export files
	Txns   int      // distinct transactions
	Golden int      // golden rows (== Rows)
}

// Generate writes exports/, golden.csv and decisions.yaml under outDir.
// Output is a pure function of seed: same seed, byte-identical files.
// cfg is used to check that the fake accounts and file names agree with config.
func Generate(cfg *config.Config, seed uint64, outDir string) (Result, error) {
	if err := checkConfig(cfg); err != nil {
		return Result{}, err
	}
	g := newGen(seed)
	g.build()
	g.finalize()

	files, golden, decisions, err := g.render()
	if err != nil {
		return Result{}, err
	}

	exportsDir := filepath.Join(outDir, "exports")
	if err := os.MkdirAll(exportsDir, 0o755); err != nil {
		return Result{}, err
	}
	// Remove stale exports so renamed files can't linger.
	old, _ := filepath.Glob(filepath.Join(exportsDir, "*.csv"))
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return Result{}, err
		}
	}

	res := Result{Txns: len(g.txns)}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(outDir, name), files[name].data, 0o644); err != nil {
			return Result{}, err
		}
		res.Files = append(res.Files, name)
		res.Rows += files[name].rows
	}
	if err := os.WriteFile(filepath.Join(outDir, "golden-crossprop.csv"), g.crossCSV(), 0o644); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "golden.csv"), golden, 0o644); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "decisions.yaml"), decisions, 0o644); err != nil {
		return Result{}, err
	}
	res.Golden = res.Rows
	return res, nil
}

func checkConfig(cfg *config.Config) error {
	for _, s := range acctSpecs {
		a, ok := cfg.Account(s.id)
		if !ok {
			return fmt.Errorf("fixtures: account %q not in config", s.id)
		}
		if a.Format != s.format {
			return fmt.Errorf("fixtures: account %s: config format %q, generator emits %q", s.id, a.Format, s.format)
		}
		if a.DefaultProperty != s.owner {
			return fmt.Errorf("fixtures: account %s: config default_property %q, generator assumes %q", s.id, a.DefaultProperty, s.owner)
		}
		name := s.filePrefix + "_" + windows[0].name + ".csv"
		var matches []string
		for _, other := range cfg.Accounts {
			for _, glob := range other.FilenameGlobs {
				if ok, _ := path.Match(glob, name); ok {
					matches = append(matches, other.ID)
					break
				}
			}
		}
		if len(matches) != 1 || matches[0] != s.id {
			return fmt.Errorf("fixtures: file %s should match only account %s's filename_globs, matched %v", name, s.id, matches)
		}
	}
	return nil
}

// finalize assigns stable ids in chronological order and computes checking balances.
func (g *gen) finalize() {
	sort.SliceStable(g.txns, func(i, j int) bool {
		a, b := g.txns[i], g.txns[j]
		if !a.date.Equal(b.date) {
			return a.date.Before(b.date)
		}
		if a.account != b.account {
			return a.account < b.account
		}
		return a.seq < b.seq
	})
	bal := map[string]int64{}
	for _, s := range acctSpecs {
		bal[s.id] = int64(s.opening)
	}
	for i, t := range g.txns {
		t.id = fmt.Sprintf("T%04d", i+1)
		if spec(t.account).format == "chase_checking" {
			bal[t.account] += int64(t.amount)
			t.balance = core.Money(bal[t.account])
		}
		if spec(t.account).format == "amex" {
			t.cardMember = cardMember
		}
	}
}

type renderedFile struct {
	data []byte
	rows int
}

func (g *gen) render() (map[string]renderedFile, []byte, []byte, error) {
	files := map[string]renderedFile{}
	var goldenRows [][]string
	firstSeen := map[string]string{} // txn id -> first file:line

	for _, s := range acctSpecs {
		for _, w := range windows {
			// Exports list newest first.
			var rows []*txn
			for i := len(g.txns) - 1; i >= 0; i-- {
				t := g.txns[i]
				if t.account == s.id && !t.date.Before(w.from) && !t.date.After(w.to) {
					rows = append(rows, t)
				}
			}
			name := "exports/" + s.filePrefix + "_" + w.name + ".csv"
			var buf bytes.Buffer
			cw := csv.NewWriter(&buf)
			if err := cw.Write(header(s)); err != nil {
				return nil, nil, nil, err
			}
			for i, t := range rows {
				if err := cw.Write(exportRow(s, t)); err != nil {
					return nil, nil, nil, err
				}
				at := fmt.Sprintf("%s:%d", name, i+2)
				if _, ok := firstSeen[t.id]; !ok {
					firstSeen[t.id] = at
				}
				goldenRows = append(goldenRows, goldenRow(name, i+2, t))
			}
			cw.Flush()
			if err := cw.Error(); err != nil {
				return nil, nil, nil, err
			}
			files[name] = renderedFile{data: buf.Bytes(), rows: len(rows)}
		}
	}

	var gb bytes.Buffer
	gw := csv.NewWriter(&gb)
	if err := gw.Write(GoldenHeader); err != nil {
		return nil, nil, nil, err
	}
	if err := gw.WriteAll(goldenRows); err != nil {
		return nil, nil, nil, err
	}

	return files, gb.Bytes(), g.decisionsYAML(firstSeen), nil
}

func header(s acctSpec) []string {
	switch s.format {
	case "chase_checking":
		if s.checkCol {
			return headerChaseChecking
		}
		return headerChaseCheckingNoCheck
	case "chase_card":
		return headerChaseCard
	default:
		return headerAmex
	}
}

func exportRow(s acctSpec, t *txn) []string {
	switch s.format {
	case "chase_checking":
		layout := "01/02/2006"
		if !s.padDates {
			layout = "1/2/2006"
		}
		row := []string{t.details, t.date.Format(layout), t.desc, t.amount.BankString(), t.bankType, t.balance.BankString()}
		if s.checkCol {
			row = append(row, t.checkNo)
		}
		return row
	case "chase_card":
		typ := t.bankType
		if typ == "" {
			typ = "Sale"
		}
		return []string{s.last4, t.date.Format("01/02/2006"), t.postDate.Format("01/02/2006"),
			t.desc, t.cardCategory, typ, t.amount.BankString(), ""}
	default: // amex: charges positive, payments/credits negative
		return []string{t.date.Format("01/02/2006"), "", t.desc, t.cardMember, "-00303", (-t.amount).BankString()}
	}
}

func goldenRow(file string, line int, t *txn) []string {
	return []string{
		file, strconv.Itoa(line), t.id, t.account, t.property, string(t.category),
		strings.ToUpper(strconv.FormatBool(t.category.Ignored())), t.truthPeriod(),
		strconv.FormatBool(t.review != ""), t.review, strconv.FormatBool(t.decision != ""),
		strconv.Itoa(t.phase), t.tag,
	}
}

// decisionsYAML lists the owner review answers that eval replays (Phase 1+).
func (g *gen) decisionsYAML(firstSeen map[string]string) []byte {
	var b strings.Builder
	b.WriteString("# Owner review answers replayed by `rentbook eval` (Phase 1+).\n")
	b.WriteString("# Generated by `rentbook fixtures gen`; do not edit by hand.\n")
	b.WriteString("# \"at\" is the first file:line where the transaction appears.\n")
	b.WriteString("closed_quarters: [2025Q4]\n")
	b.WriteString("decisions:\n")
	for _, t := range g.txns {
		if t.decision == "" {
			continue
		}
		fmt.Fprintf(&b, "  - at: %s\n    txn_id: %s\n", firstSeen[t.id], t.id)
		if t.property != spec(t.account).owner {
			fmt.Fprintf(&b, "    property: %s\n", t.property)
		}
		if t.period != "" {
			fmt.Fprintf(&b, "    period: %q\n", t.period)
		}
		fmt.Fprintf(&b, "    note: %q\n", t.decision)
	}
	return []byte(b.String())
}

// CrossHeader is the header of golden-crossprop.csv.
var CrossHeader = []string{"date", "kind", "owed_by", "owed_to", "amount", "note"}

func (g *gen) crossCSV() []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write(CrossHeader)
	sort.SliceStable(g.crossprop, func(i, j int) bool { return g.crossprop[i].date.Before(g.crossprop[j].date) })
	for _, e := range g.crossprop {
		_ = w.Write([]string{e.date.Format("2006-01-02"), e.kind, e.owedBy, e.owedTo, e.amount.BankString(), e.note})
	}
	w.Flush()
	return b.Bytes()
}
