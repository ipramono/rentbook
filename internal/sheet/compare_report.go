package sheet

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ipramono/rentbook/internal/core"
)

// Verdicts for explanations.yaml (SPEC.md §9).
const (
	VerdictToolBug      = "tool_bug"
	VerdictSheetMistake = "sheet_mistake"
	VerdictAccepted     = "accepted"
)

// Explanation is the owner's verdict on one diff.
type Explanation struct {
	Verdict string `yaml:"verdict"`
	Note    string `yaml:"note"`
}

// LoadExplanations parses explanations.yaml: diff id -> {verdict, note}.
func LoadExplanations(r io.Reader) (map[string]Explanation, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	out := map[string]Explanation{}
	if err := yaml.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("explanations: %w", err)
	}
	for id, e := range out {
		switch e.Verdict {
		case VerdictToolBug, VerdictSheetMistake, VerdictAccepted:
		default:
			return nil, fmt.Errorf("explanations: %s: verdict must be tool_bug, sheet_mistake or accepted, got %q", id, e.Verdict)
		}
	}
	return out, nil
}

// Informational reports whether a diff kind needs no explanation
// (label spelling and small date shifts are shown but don't block).
func Informational(kind string) bool { return kind == DiffSourceName || kind == DiffDate }

// Unexplained counts diffs that need a verdict but have none (or are tool bugs).
func Unexplained(res Result, ex map[string]Explanation) (unexplained, toolBugs int) {
	for _, d := range res.Diffs {
		if Informational(d.Kind) {
			continue
		}
		switch e, ok := ex[d.ID]; {
		case !ok:
			unexplained++
		case e.Verdict == VerdictToolBug:
			toolBugs++
		}
	}
	return unexplained, toolBugs
}

var kindOrder = []string{DiffProperty, DiffCategory, DiffAmount, DiffIgnore, OnlyInSheet, OnlyInTool, DiffDate, DiffSourceName}

var kindTitle = map[string]string{
	DiffProperty: "Different property (tab)", DiffCategory: "Different category", DiffAmount: "Different amount",
	DiffIgnore: "Different Ignore flag", OnlyInSheet: "Only in the sheet", OnlyInTool: "Only in the tool",
	DiffDate: "Date differs (info)", DiffSourceName: "Source label differs (info)",
}

// WriteCompareMarkdown writes a human-readable comparison report.
func WriteCompareMarkdown(w io.Writer, quarter string, res Result, ex map[string]Explanation) error {
	b := &strings.Builder{}
	unexpl, bugs := Unexplained(res, ex)
	fmt.Fprintf(b, "# Shadow comparison %s: tool vs. sheet\n\n", quarter)
	fmt.Fprintf(b, "Matched rows: %d · differences: %d · **unexplained: %d** · open tool bugs: %d · generated mirror lines set aside: %d\n\n", res.Matched, len(res.Diffs), unexpl, bugs, res.Generated)
	fmt.Fprintf(b, "Record a verdict per diff id in `explanations.yaml`:\n\n```yaml\n<id>: { verdict: tool_bug | sheet_mistake | accepted, note: \"...\" }\n```\n\n")

	props := make([]string, 0, len(res.ToolTotals))
	for p := range res.ToolTotals {
		props = append(props, p)
	}
	sort.Strings(props)
	fmt.Fprintf(b, "## Category totals\n\n| Property | Category | Tool | Sheet | Delta |\n|---|---|---:|---:|---:|\n")
	for _, p := range props {
		for _, c := range core.PnLCategories {
			t, s := res.ToolTotals[p][c], res.SheetTotals[p][c]
			if t == 0 && s == 0 {
				continue
			}
			delta := ""
			if t != s {
				delta = "**" + (t - s).SheetString() + "**"
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", p, c, t.SheetString(), s.SheetString(), delta)
		}
	}

	byKind := map[string][]Diff{}
	for _, d := range res.Diffs {
		byKind[d.Kind] = append(byKind[d.Kind], d)
	}
	for _, k := range kindOrder {
		ds := byKind[k]
		if len(ds) == 0 {
			continue
		}
		fmt.Fprintf(b, "\n## %s (%d)\n\n| id | tab:line | date | amount | description | sheet | tool | verdict |\n|---|---|---|---:|---|---|---|---|\n", kindTitle[k], len(ds))
		for _, d := range ds {
			loc, date, amt, desc := "", "", "", ""
			if d.Sheet != nil {
				loc = fmt.Sprintf("%s:%d", d.Sheet.Property, d.Sheet.Line)
				date, amt, desc = d.Sheet.Date.Format(DateLayout), d.Sheet.Amount.SheetString(), d.Sheet.Description
			} else if d.Tool != nil {
				loc = "(tool " + d.ToolProperty + ")"
				date, amt, desc = d.Tool.Date.Format(DateLayout), d.Tool.Amount.SheetString(), d.Tool.Description
			}
			want, got := d.Want, d.Got
			if k == OnlyInSheet {
				want = string(d.Sheet.Category)
			}
			if k == OnlyInTool {
				got = string(d.Tool.Category)
			}
			verdict := ""
			if e, ok := ex[d.ID]; ok {
				verdict = e.Verdict
				if e.Note != "" {
					verdict += ": " + e.Note
				}
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n", d.ID, loc, date, amt, mdCell(short(desc, 70)), mdCell(want), mdCell(got), mdCell(verdict))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteCompareCSV writes one line per diff for spreadsheet use.
func WriteCompareCSV(w io.Writer, res Result, ex map[string]Explanation) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "kind", "tab", "line", "date", "amount", "description", "sheet", "tool", "verdict", "note"})
	for _, d := range res.Diffs {
		tab, line, date, amt, desc := "", "", "", "", ""
		if d.Sheet != nil {
			tab, line = d.Sheet.Property, fmt.Sprint(d.Sheet.Line)
			date, amt, desc = d.Sheet.Date.Format(DateLayout), d.Sheet.Amount.SheetString(), d.Sheet.Description
		} else if d.Tool != nil {
			date, amt, desc = d.Tool.Date.Format(DateLayout), d.Tool.Amount.SheetString(), d.Tool.Description
		}
		e := ex[d.ID]
		if err := cw.Write([]string{d.ID, d.Kind, tab, line, date, amt, desc, d.Want, d.Got, e.Verdict, e.Note}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func mdCell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }
