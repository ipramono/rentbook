package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Proposal is a rule suggested from an owner's correction (SPEC.md §5.3).
type Proposal struct {
	Kind    string   // "category" or "property"
	Spec    RuleSpec // ready to append
	Warning string   // set when the rule would not take effect for this row
}

var (
	achCompany = regexp.MustCompile(`ORIG CO NAME:(.+?)\s+ORIG ID:`)
	zelle      = regexp.MustCompile(`^(ZELLE PAYMENT (?:FROM|TO) .+?)(?:\s+\S*\d\S*)*$`)
)

// CandidatePattern derives a readable substring of descNorm to match on:
// the ACH company, the Zelle counterparty, or the longest run of words
// without digits. The result is always a substring of descNorm.
func CandidatePattern(descNorm string) string {
	if m := achCompany.FindStringSubmatch(descNorm); m != nil {
		return "ORIG CO NAME:" + strings.TrimSpace(m[1])
	}
	if m := zelle.FindStringSubmatch(descNorm); m != nil {
		return strings.TrimSpace(m[1])
	}
	words := strings.Fields(descNorm)
	clean := func(w string) bool {
		return !strings.ContainsAny(w, "0123456789") && strings.Trim(w, ".*#-/") != ""
	}
	// gluedPrefix returns the clean part before a code glued on with * or #
	// ("PRIME*AB12CD" -> "PRIME"); it can end a run but not continue it.
	gluedPrefix := func(w string) string {
		if k := strings.IndexAny(w, "*#"); k > 0 && clean(w[:k]) {
			return w[:k]
		}
		return ""
	}
	best := ""
	for i := 0; i < len(words); {
		if !clean(words[i]) {
			i++
			continue
		}
		j := i
		for j < len(words) && clean(words[j]) {
			j++
		}
		run := strings.Join(words[i:j], " ")
		if j < len(words) {
			if g := gluedPrefix(words[j]); g != "" {
				run += " " + g
			}
		}
		if len(run) > len(best) {
			best = run
		}
		i = j
	}
	if best = strings.TrimRight(best, ".*-/ "); best == "" {
		return descNorm
	}
	return best
}

// ProposeCategory suggests a category rule that makes in resolve to want.
// It adds an account condition when that is needed to win a same-length tie.
func ProposeCategory(e *Engine, in Input, want core.Category) Proposal {
	pat := CandidatePattern(in.DescNorm)
	spec := RuleSpec{Match: pat, Category: string(want)}
	p := Proposal{Kind: "category", Spec: spec}
	if got := e.with("category", spec).Category(in); got.Category == want {
		return p
	}
	spec.Account = StringList{in.AccountID}
	p.Spec = spec
	if got := e.with("category", spec).Category(in); got.Category != want {
		p.Warning = "an existing longer rule would still win for this row; consider editing the pattern"
		if len(got.Conflict) > 0 {
			p.Warning = "would still tie with " + strings.Join(got.Conflict, ", ")
		}
	}
	return p
}

// ProposeProperty suggests a property rule (pattern + account) for a row the
// owner moved to another property. It returns false when the account default
// already gives that property.
func ProposeProperty(e *Engine, cfg *config.Config, in Input, want string) (Proposal, bool) {
	acct, _ := cfg.Account(in.AccountID)
	if want == "" || (want == acct.DefaultProperty && !e.Property(in, acct.DefaultProperty).Ambiguous && e.Property(in, acct.DefaultProperty).Property == want) {
		return Proposal{}, false
	}
	spec := RuleSpec{Match: CandidatePattern(in.DescNorm), Account: StringList{in.AccountID}, Property: want}
	p := Proposal{Kind: "property", Spec: spec}
	if got := e.with("property", spec).Property(in, acct.DefaultProperty); got.Property != want || got.Ambiguous {
		p.Warning = "an existing property rule would still decide this row (e.g. an amount split); consider a decision instead"
	}
	return p, true
}

// with returns a copy of e with one extra (unvalidated) rule, for previews.
func (e *Engine) with(kind string, s RuleSpec) *Engine {
	r := &rule{kind: kind, spec: s, id: "(proposed)", category: core.Category(s.Category)}
	r.literal = core.NormalizeDescription(s.Match)
	if len(s.Account) > 0 {
		r.conditions = 1
	}
	if s.Direction != "" {
		r.conditions++
	}
	if s.Amount != nil {
		r.conditions++
	}
	cp := &Engine{category: append([]*rule{}, e.category...), property: append([]*rule{}, e.property...)}
	if kind == "category" {
		cp.category = append(cp.category, r)
	} else {
		cp.property = append(cp.property, r)
	}
	return cp
}

// Preview applies a proposal to inputs and counts matches and changes:
// how many inputs the new rule would decide, and how many of those would
// end up with a different category/property than the current engine gives.
func (e *Engine) Preview(p Proposal, inputs []Input, defaults map[string]string) (matched, changed int) {
	next := e.with(p.Kind, p.Spec)
	for _, in := range inputs {
		if p.Kind == "category" {
			got := next.Category(in)
			if got.RuleID != "(proposed)" {
				continue
			}
			matched++
			if e.Category(in).Category != got.Category {
				changed++
			}
		} else {
			got := next.Property(in, defaults[in.AccountID])
			if got.RuleID != "(proposed)" {
				continue
			}
			matched++
			if e.Property(in, defaults[in.AccountID]).Property != got.Property {
				changed++
			}
		}
	}
	return matched, changed
}

// FormatSpec renders a rule as one YAML flow mapping.
func FormatSpec(s RuleSpec) string {
	parts := []string{}
	if s.Match != "" {
		parts = append(parts, "match: "+strconv.Quote(s.Match))
	}
	if s.Regex != "" {
		parts = append(parts, "regex: "+strconv.Quote(s.Regex))
	}
	switch len(s.Account) {
	case 0:
	case 1:
		parts = append(parts, "account: "+s.Account[0])
	default:
		parts = append(parts, "account: ["+strings.Join(s.Account, ", ")+"]")
	}
	if s.Direction != "" {
		parts = append(parts, "direction: "+s.Direction)
	}
	if s.Category != "" {
		parts = append(parts, "category: "+strconv.Quote(s.Category))
	}
	if s.Property != "" {
		parts = append(parts, "property: "+s.Property)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// AppendRule inserts a rule at the top of its section in the rules file
// (category_rules or property_rules, creating the section if needed),
// validates the whole file, and writes it atomically. On any validation
// error the file is left untouched.
func AppendRule(path string, cfg *config.Config, p Proposal, comment string) (*Engine, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	section := "category_rules:"
	if p.Kind == "property" {
		section = "property_rules:"
	}
	line := "  - " + FormatSpec(p.Spec)
	if comment != "" {
		line += "   # " + comment
	}
	lines := strings.Split(string(data), "\n")
	inserted := false
	for i, l := range lines {
		if strings.TrimRight(l, " ") == section {
			lines = append(lines[:i+1], append([]string{line}, lines[i+1:]...)...)
			inserted = true
			break
		}
	}
	if !inserted {
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), section) {
				return nil, fmt.Errorf("rules: %s uses an inline form; add the rule by hand: %s", section, FormatSpec(p.Spec))
			}
		}
		lines = append(lines, "", section, line)
	}
	out := []byte(strings.Join(lines, "\n"))
	eng, err := Load(out, cfg)
	if err != nil {
		return nil, fmt.Errorf("rules: adding the rule would make the file invalid, nothing written: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rules-*.yaml")
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return eng, nil
}
