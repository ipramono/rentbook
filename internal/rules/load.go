// Package rules loads the owner's hand-editable rules file and decides a
// transaction's category and property (SPEC.md §5.1–5.2).
package rules

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// File is the YAML shape of rules.yaml.
type File struct {
	CategoryRules []RuleSpec `yaml:"category_rules"`
	PropertyRules []RuleSpec `yaml:"property_rules"`
}

// RuleSpec is one rule as written by the owner.
type RuleSpec struct {
	ID      string     `yaml:"id,omitempty"`
	Match   string     `yaml:"match,omitempty"`
	Regex   string     `yaml:"regex,omitempty"`
	Account StringList `yaml:"account,omitempty"`
	// CardMember limits the rule to rows whose card member alias (config
	// card_members) is one of these.
	CardMember StringList        `yaml:"card_member,omitempty"`
	Direction  string            `yaml:"direction,omitempty"` // in | out
	Amount     *AmountCond       `yaml:"amount,omitempty"`
	Category   string            `yaml:"category,omitempty"`  // category rules
	Property   string            `yaml:"property,omitempty"`  // property rules
	ByAmount   map[string]string `yaml:"by_amount,omitempty"` // property rules: amount -> property
	Tolerance  string            `yaml:"tolerance,omitempty"` // by_amount window: "3%" or "5.00" (default exact)

	line int // position in the file, for messages
}

// StringList accepts a scalar or a sequence.
type StringList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *StringList) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*s = StringList{n.Value}
		return nil
	case yaml.SequenceNode:
		var l []string
		if err := n.Decode(&l); err != nil {
			return err
		}
		*s = l
		return nil
	}
	return fmt.Errorf("line %d: account must be a string or a list", n.Line)
}

// AmountCond is either an exact amount or an inclusive signed range.
type AmountCond struct {
	Exact    *core.Money
	Min, Max *core.Money
}

// UnmarshalYAML accepts `amount: -1234.56` or `amount: {min: -5000, max: -1000}`.
// Amounts are parsed from the literal text, never through floats.
func (a *AmountCond) UnmarshalYAML(n *yaml.Node) error {
	parse := func(v *yaml.Node) (*core.Money, error) {
		if v.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("line %d: amount must be a number", v.Line)
		}
		m, err := core.ParseMoney(v.Value)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", v.Line, err)
		}
		return &m, nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		m, err := parse(n)
		a.Exact = m
		return err
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i].Value, n.Content[i+1]
			m, err := parse(v)
			if err != nil {
				return err
			}
			switch k {
			case "min":
				a.Min = m
			case "max":
				a.Max = m
			default:
				return fmt.Errorf("line %d: amount: unknown key %q (want min, max)", v.Line, k)
			}
		}
		if a.Min == nil && a.Max == nil {
			return fmt.Errorf("line %d: amount range needs min and/or max", n.Line)
		}
		return nil
	}
	return fmt.Errorf("line %d: amount must be a number or {min, max}", n.Line)
}

// LoadFile reads and compiles a rules file. cfg may be nil; when given,
// account ids and property codes are checked against it.
func LoadFile(path string, cfg *config.Config) (*Engine, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Load(data, cfg)
}

// Load parses and compiles rules YAML. Every problem is reported, not just the first.
func Load(data []byte, cfg *config.Config) (*Engine, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) { // empty file = no rules
		return nil, fmt.Errorf("rules: %w", err)
	}
	attachLines(&root, &f)
	return compile(f, cfg)
}

// attachLines records each rule's line number from the YAML node tree.
func attachLines(root *yaml.Node, f *File) {
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return
	}
	m := root.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		var target []RuleSpec
		switch m.Content[i].Value {
		case "category_rules":
			target = f.CategoryRules
		case "property_rules":
			target = f.PropertyRules
		default:
			continue
		}
		for j, item := range m.Content[i+1].Content {
			if j < len(target) {
				target[j].line = item.Line
			}
		}
	}
}

func compile(f File, cfg *config.Config) (*Engine, error) {
	var errs []error
	e := &Engine{}
	ids := map[string]bool{}
	accounts, props := map[string]bool{}, map[string]bool{}
	if cfg != nil {
		for _, a := range cfg.Accounts {
			accounts[a.ID] = true
		}
		for _, p := range cfg.Properties {
			props[p.Code] = true
		}
	}

	build := func(kind string, s RuleSpec) (*rule, []error) {
		var es []error
		bad := func(format string, args ...any) {
			es = append(es, fmt.Errorf("rules: line %d (%s rule %s): %s", s.line, kind, describe(s), fmt.Sprintf(format, args...)))
		}
		r := &rule{spec: s, kind: kind}
		switch {
		case s.Match != "" && s.Regex != "":
			bad("use match or regex, not both")
		case s.Match != "":
			r.literal = core.NormalizeDescription(s.Match)
			if r.literal == "" {
				bad("match is blank")
			}
		case s.Regex != "":
			re, err := regexp.Compile("(?i)" + s.Regex)
			switch {
			case err != nil:
				bad("invalid regex: %v", err)
			case re.MatchString(""):
				bad("regex matches the empty string")
			default:
				r.re = re
			}
		default:
			bad("needs match or regex")
		}
		for _, a := range s.Account {
			if cfg != nil && !accounts[a] {
				bad("unknown account %q", a)
			}
		}
		for _, m := range s.CardMember {
			if cfg != nil && !cfg.IsCardMemberAlias(m) {
				bad("unknown card_member %q (add it to card_members in config)", m)
			}
		}
		switch s.Direction {
		case "", "in", "out":
		default:
			bad("direction must be in or out, got %q", s.Direction)
		}
		if s.Amount != nil && s.Amount.Min != nil && s.Amount.Max != nil && *s.Amount.Min > *s.Amount.Max {
			bad("amount min is greater than max")
		}
		r.conditions = len(s.Account)
		if len(s.Account) > 0 {
			r.conditions = 1
		}
		if len(s.CardMember) > 0 {
			r.conditions++
		}
		if s.Direction != "" {
			r.conditions++
		}
		if s.Amount != nil {
			r.conditions++
		}

		if kind == "category" {
			if s.Property != "" || len(s.ByAmount) > 0 {
				bad("property/by_amount belong in property_rules")
			}
			c := core.Category(s.Category)
			if !c.Valid() {
				bad("unknown category %q", s.Category)
			} else if c == core.DueToFrom {
				bad("%q is derived, never assigned by rules", s.Category)
			}
			r.category = c
		} else {
			if s.Category != "" {
				bad("category belongs in category_rules")
			}
			switch {
			case s.Property != "" && len(s.ByAmount) > 0:
				bad("use property or by_amount, not both")
			case s.Property != "":
				if cfg != nil && !props[s.Property] {
					bad("unknown property %q", s.Property)
				}
			case len(s.ByAmount) > 0:
				r.byAmount = map[core.Money]string{}
				keys := make([]string, 0, len(s.ByAmount))
				for k := range s.ByAmount {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					p := s.ByAmount[k]
					m, err := core.ParseMoney(k)
					if err != nil {
						bad("by_amount key %q: %v", k, err)
						continue
					}
					if cfg != nil && !props[p] {
						bad("by_amount: unknown property %q", p)
					}
					r.byAmount[m] = p
				}
				r.conditions++ // the amount table is itself a condition
				if s.Tolerance != "" {
					tol, err := parseTolerance(s.Tolerance)
					if err != nil {
						bad("tolerance: %v", err)
					}
					r.tolerance = tol
					if msg := overlapping(r.byAmount, tol); msg != "" {
						bad("%s", msg)
					}
				}
			default:
				bad("needs property or by_amount")
			}
			if s.Tolerance != "" && len(s.ByAmount) == 0 {
				bad("tolerance only applies to by_amount")
			}
		}

		r.id = s.ID
		if r.id == "" {
			r.id = autoID(kind, s)
		}
		if ids[r.id] {
			n := 2
			for ids[fmt.Sprintf("%s#%d", r.id, n)] {
				n++
			}
			if s.ID != "" {
				bad("duplicate id %q", s.ID)
			}
			r.id = fmt.Sprintf("%s#%d", r.id, n)
		}
		ids[r.id] = true
		return r, es
	}

	for _, s := range f.CategoryRules {
		r, es := build("category", s)
		errs = append(errs, es...)
		e.category = append(e.category, r)
	}
	for _, s := range f.PropertyRules {
		r, es := build("property", s)
		errs = append(errs, es...)
		e.property = append(e.property, r)
	}
	errs = append(errs, duplicateConflicts(e.category)...)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return e, nil
}

// duplicateConflicts flags rules with identical patterns and conditions but
// different categories: they could never be resolved by precedence.
func duplicateConflicts(rs []*rule) []error {
	var errs []error
	seen := map[string]*rule{}
	for _, r := range rs {
		k := r.signature()
		if prev, ok := seen[k]; ok && prev.category != r.category {
			errs = append(errs, fmt.Errorf("rules: line %d and line %d: same pattern and conditions, different categories (%s vs %s)",
				prev.spec.line, r.spec.line, prev.category, r.category))
		}
		seen[k] = r
	}
	return errs
}

func describe(s RuleSpec) string {
	switch {
	case s.ID != "":
		return s.ID
	case s.Match != "":
		return fmt.Sprintf("%q", s.Match)
	case s.Regex != "":
		return fmt.Sprintf("/%s/", s.Regex)
	}
	return "(no pattern)"
}

func autoID(kind string, s RuleSpec) string {
	p := s.Match
	if p == "" {
		p = s.Regex
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(p) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	id := strings.TrimSuffix(b.String(), "-")
	if id == "" {
		id = "rule"
	}
	if kind == "property" {
		return "prop:" + id
	}
	return id
}

// tolerance is an allowed distance from a by_amount entry: either a fixed
// amount in cents or a percentage of the entry (in basis points).
type tolerance struct {
	abs core.Money
	bps int64 // 1% = 100
}

func (t tolerance) window(target core.Money) core.Money {
	if t.bps > 0 {
		a := int64(target)
		if a < 0 {
			a = -a
		}
		return core.Money(a * t.bps / 10000)
	}
	return t.abs
}

func parseTolerance(s string) (tolerance, error) {
	s = strings.TrimSpace(s)
	if p, ok := strings.CutSuffix(s, "%"); ok {
		m, err := core.ParseMoney(p) // "2.5" -> 250 = basis points
		if err != nil || m <= 0 || m > 5000 {
			return tolerance{}, fmt.Errorf("percentage %q must be between 0 and 50%%", s)
		}
		return tolerance{bps: int64(m)}, nil
	}
	m, err := core.ParseMoney(s)
	if err != nil || m <= 0 {
		return tolerance{}, fmt.Errorf("%q must be a positive amount or a percentage like 3%%", s)
	}
	return tolerance{abs: m}, nil
}

// overlapping reports by_amount entries for different properties whose
// windows overlap; such a table could not decide, so it is rejected.
func overlapping(byAmount map[core.Money]string, t tolerance) string {
	amts := make([]core.Money, 0, len(byAmount))
	for a := range byAmount {
		amts = append(amts, a)
	}
	sort.Slice(amts, func(i, j int) bool { return amts[i] < amts[j] })
	for i := 0; i+1 < len(amts); i++ {
		a, b := amts[i], amts[i+1]
		if byAmount[a] != byAmount[b] && a+t.window(a) >= b-t.window(b) {
			return fmt.Sprintf("tolerance windows of %s (%s) and %s (%s) overlap; narrow the tolerance",
				a.BankString(), byAmount[a], b.BankString(), byAmount[b])
		}
	}
	return ""
}
