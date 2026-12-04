package sheet

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
)

// Row is one ledger row read from a hand-made sheet tab.
type Row struct {
	Property    string // the tab's property
	Line        int    // 1-based line in the tab CSV
	Date        time.Time
	Description string
	Amount      core.Money
	Ignore      bool
	Notes       string
	Source      string
	Category    core.Category
}

// ParseTab reads a tab downloaded as CSV (File > Download > CSV). It finds the
// header row (the first containing Date, Description and Amount), reads only
// the ledger columns by name, and skips formula-only rows (no date and no
// amount, e.g. "NOT FOUND / ERROR" placeholders). A row with a date but a bad
// amount is an error, never silently skipped.
func ParseTab(r io.Reader, property, name string) ([]Row, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	hdr, col := -1, map[string]int{}
	for i, rec := range recs {
		m := map[string]int{}
		for j, c := range rec {
			c = strings.TrimSpace(strings.TrimPrefix(c, "\uFEFF"))
			if _, dup := m[c]; !dup {
				m[c] = j
			}
		}
		_, d := m["Date"]
		_, ds := m["Description"]
		_, a := m["Amount"]
		if d && ds && a {
			hdr, col = i, m
			break
		}
	}
	if hdr < 0 {
		return nil, fmt.Errorf("%s: no header row with Date, Description, Amount", name)
	}
	get := func(rec []string, name string) string {
		if j, ok := col[name]; ok && j < len(rec) {
			return strings.TrimSpace(rec[j])
		}
		return ""
	}
	var rows []Row
	var errs []error
	for i := hdr + 1; i < len(recs); i++ {
		rec, line := recs[i], i+1
		ds, as := get(rec, "Date"), get(rec, "Amount")
		if ds == "" && as == "" {
			continue // formula-only or blank row
		}
		d, err := parseSheetDate(ds)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s:%d: %w", name, line, err))
			continue
		}
		amt, err := core.ParseMoney(as)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s:%d: %w", name, line, err))
			continue
		}
		desc := ""
		if j, ok := col["Description"]; ok && j < len(rec) {
			desc = rec[j]
		}
		rows = append(rows, Row{
			Property: property, Line: line, Date: d, Description: desc, Amount: amt,
			Ignore: strings.EqualFold(get(rec, "Ignore"), "TRUE"), Notes: get(rec, "Notes"),
			Source: get(rec, "Source"), Category: core.Category(get(rec, "Category")),
		})
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return rows, nil
}

func parseSheetDate(s string) (time.Time, error) {
	for _, l := range []string{"01/02/2006", "1/2/2006"} {
		if d, err := time.Parse(l, s); err == nil {
			return d, nil
		}
	}
	return time.Time{}, fmt.Errorf("date %q is not MM/DD/YYYY", s)
}

// Diff kinds.
const (
	OnlyInTool     = "only_in_tool"
	OnlyInSheet    = "only_in_sheet"
	DiffProperty   = "property"
	DiffCategory   = "category"
	DiffAmount     = "amount"
	DiffIgnore     = "ignore"
	DiffDate       = "date"
	DiffSourceName = "source_label" // informational: label spelling only
)

// Diff is one difference between the tool and the sheet.
type Diff struct {
	ID           string // stable id for explanations.yaml
	Kind         string
	Tool         *report.LedgerRow
	Sheet        *Row
	ToolProperty string
	Want, Got    string // sheet value, tool value (for field diffs)
}

// Pair is a tool row matched to a sheet row.
type Pair struct {
	Tool          report.LedgerRow
	ToolProperty  string
	Sheet         Row
	AmountDiffers bool // matched by date and description only
}

// Result of a comparison.
type Result struct {
	Pairs       []Pair
	Matched     int
	Generated   int // tool mirror lines (SPEC.md §6.3), set aside rather than matched
	Diffs       []Diff
	ToolTotals  map[string]map[core.Category]core.Money // property -> totals
	SheetTotals map[string]map[core.Category]core.Money
}

// MaxDateSkew is how far apart a tool row and a sheet row may be dated and still match.
const MaxDateSkew = 3 * 24 * time.Hour

// Compare matches tool ledger rows (by property) against sheet rows.
// Pass 1 pairs rows with the same amount and dates within MaxDateSkew,
// best date then best description similarity first. Pass 2 pairs leftovers
// with near dates and similar descriptions but different amounts.
func Compare(tool map[string][]report.LedgerRow, sheet []Row) Result {
	type trow struct {
		r    report.LedgerRow
		prop string
		used bool
	}
	var ts []*trow
	props := make([]string, 0, len(tool))
	for p := range tool {
		props = append(props, p)
	}
	sort.Strings(props)
	generated := 0
	for _, p := range props {
		for _, r := range tool[p] {
			if r.Generated {
				generated++
				continue
			}
			ts = append(ts, &trow{r: r, prop: p})
		}
	}
	sused := make([]bool, len(sheet))

	type pair struct {
		si, ti int
		days   int
		sim    float64
	}
	match := func(sameAmount bool, minSim float64) []pair {
		var cands []pair
		for si, s := range sheet {
			if sused[si] {
				continue
			}
			for ti, t := range ts {
				if t.used {
					continue
				}
				if sameAmount != (s.Amount == t.r.Amount) {
					continue
				}
				dd := s.Date.Sub(t.r.Date)
				if dd < 0 {
					dd = -dd
				}
				if dd > MaxDateSkew {
					continue
				}
				sim := similarity(s.Description, t.r.Description)
				if sim < minSim {
					continue
				}
				cands = append(cands, pair{si, ti, int(dd / (24 * time.Hour)), sim})
			}
		}
		sort.SliceStable(cands, func(i, j int) bool {
			a, b := cands[i], cands[j]
			if a.days != b.days {
				return a.days < b.days
			}
			if a.sim != b.sim {
				return a.sim > b.sim
			}
			if a.si != b.si {
				return a.si < b.si
			}
			return a.ti < b.ti
		})
		var out []pair
		for _, c := range cands {
			if sused[c.si] || ts[c.ti].used {
				continue
			}
			sused[c.si], ts[c.ti].used = true, true
			out = append(out, c)
		}
		return out
	}

	res := Result{Generated: generated, ToolTotals: map[string]map[core.Category]core.Money{}, SheetTotals: map[string]map[core.Category]core.Money{}}
	add := func(d Diff) {
		key := d.Kind
		if d.Sheet != nil {
			key += fmt.Sprintf("|s:%s:%s:%s:%s", d.Sheet.Property, d.Sheet.Date.Format("2006-01-02"), d.Sheet.Amount.BankString(), core.NormalizeDescription(d.Sheet.Description))
		}
		if d.Tool != nil {
			key += "|t:" + d.Tool.Key
		}
		sum := sha256.Sum256([]byte(key))
		d.ID = hex.EncodeToString(sum[:])[:8]
		res.Diffs = append(res.Diffs, d)
	}

	fieldDiffs := func(p pair, amountDiffers bool) {
		s, t := &sheet[p.si], ts[p.ti]
		tr := t.r
		res.Matched++
		res.Pairs = append(res.Pairs, Pair{Tool: tr, ToolProperty: t.prop, Sheet: *s, AmountDiffers: amountDiffers})
		if amountDiffers {
			add(Diff{Kind: DiffAmount, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: s.Amount.SheetString(), Got: tr.Amount.SheetString()})
		}
		if s.Property != t.prop {
			add(Diff{Kind: DiffProperty, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: s.Property, Got: t.prop})
		}
		if s.Category != tr.Category {
			add(Diff{Kind: DiffCategory, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: string(s.Category), Got: string(tr.Category)})
		}
		if s.Ignore != tr.Ignore {
			add(Diff{Kind: DiffIgnore, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: boolStr(s.Ignore), Got: boolStr(tr.Ignore)})
		}
		if !s.Date.Equal(tr.Date) {
			add(Diff{Kind: DiffDate, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: s.Date.Format(DateLayout), Got: tr.Date.Format(DateLayout)})
		}
		if normLabel(s.Source) != normLabel(tr.Source) {
			add(Diff{Kind: DiffSourceName, Tool: &tr, Sheet: s, ToolProperty: t.prop, Want: s.Source, Got: tr.Source})
		}
	}
	for _, p := range match(true, 0) {
		fieldDiffs(p, false)
	}
	for _, p := range match(false, minAmountDiffSimilarity) {
		fieldDiffs(p, true)
	}
	for si := range sheet {
		if !sused[si] {
			add(Diff{Kind: OnlyInSheet, Sheet: &sheet[si]})
		}
	}
	for _, t := range ts {
		if !t.used {
			tr := t.r
			add(Diff{Kind: OnlyInTool, Tool: &tr, ToolProperty: t.prop})
		}
	}

	for _, p := range props {
		res.ToolTotals[p] = report.Totals(tool[p])
	}
	byProp := map[string][]report.LedgerRow{}
	for _, s := range sheet {
		byProp[s.Property] = append(byProp[s.Property], report.LedgerRow{Amount: s.Amount, Category: s.Category})
	}
	for p, rows := range byProp {
		res.SheetTotals[p] = report.Totals(rows)
	}
	for _, p := range props {
		if res.SheetTotals[p] == nil {
			res.SheetTotals[p] = report.Totals(nil)
		}
	}
	return res
}

// minAmountDiffSimilarity is how alike two descriptions must be for rows with
// different amounts to be reported as "same row, amount differs".
const minAmountDiffSimilarity = 0.6

// achBoilerplate are ACH field labels shared by every ACH description; they
// say nothing about the counterparty, so they don't count toward similarity.
var achBoilerplate = map[string]bool{
	"ORIG": true, "CO": true, "NAME": true, "ID": true, "DESC": true, "DATE": true, "ENTRY": true,
	"DESCR": true, "SEC": true, "TRACE": true, "EED": true, "IND": true, "CCD": true, "PPD": true, "WEB": true, "TRN": true,
}

// similarity is the Jaccard index of the meaningful words of two descriptions:
// words containing digits (reference numbers) and ACH labels are ignored.
// Similarity is the share of meaningful words two descriptions have in
// common (0..1), ignoring reference numbers and ACH field labels.
func Similarity(a, b string) float64 { return similarity(a, b) }

func similarity(a, b string) float64 {
	ta, tb := tokens(a), tokens(b)
	if len(ta) == 0 && len(tb) == 0 {
		return 1
	}
	inter := 0
	for t := range ta {
		if tb[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(ta)+len(tb)-inter)
}

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	words := strings.FieldsFunc(core.NormalizeDescription(s), func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '&'
	})
	for _, w := range words {
		if achBoilerplate[w] || strings.ContainsAny(w, "0123456789") {
			continue
		}
		out[w] = true
	}
	return out
}

// normLabel compares source labels ignoring spacing ("Chase0909" == "Chase 0909 ").
func normLabel(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), "")) }

func boolStr(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}
