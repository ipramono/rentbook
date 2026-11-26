package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/ipramono/rentbook/internal/core"
)

// Engine evaluates compiled rules. It is immutable and safe for concurrent use.
type Engine struct {
	category []*rule
	property []*rule
}

type rule struct {
	id         string
	kind       string // category | property
	spec       RuleSpec
	literal    string // normalized substring (match rules)
	re         *regexp.Regexp
	conditions int
	category   core.Category
	byAmount   map[core.Money]string
	tolerance  tolerance
}

// Input is what rules look at.
type Input struct {
	AccountID  string
	Amount     core.Money
	DescNorm   string // core.NormalizeDescription of the description
	CardMember string // card member alias, if the export has one
}

// InputOf returns the rule input for a transaction.
func InputOf(t core.Transaction) Input {
	return Input{AccountID: t.AccountID, Amount: t.Amount, DescNorm: t.DescriptionNorm, CardMember: t.CardMember}
}

// CategoryResult is the outcome of category rules.
type CategoryResult struct {
	Category core.Category // empty when no rule decided
	RuleID   string        // winning rule (provenance)
	Conflict []string      // tied rule ids with different categories -> review
}

// Decided reports whether a single category was chosen.
func (r CategoryResult) Decided() bool { return r.Category != "" }

// PropertyResult is the outcome of property rules.
type PropertyResult struct {
	Property  string // the chosen property (default when no rule matched)
	RuleID    string // empty when the account default was used
	Ambiguous bool   // a rule matched but couldn't decide -> review, never guessed
	Approx    bool   // decided by a by_amount tolerance window, not an exact amount
	Reason    string
}

// matchLen returns the matched length, or -1 if r doesn't match in.
func (r *rule) matchLen(in Input) int {
	n := -1
	switch {
	case r.literal != "":
		if strings.Contains(in.DescNorm, r.literal) {
			n = len(r.literal)
		}
	case r.re != nil:
		if loc := r.re.FindStringIndex(in.DescNorm); loc != nil {
			n = loc[1] - loc[0]
		}
	}
	if n < 0 {
		return -1
	}
	s := r.spec
	if len(s.Account) > 0 && !contains(s.Account, in.AccountID) {
		return -1
	}
	if len(s.CardMember) > 0 && !contains(s.CardMember, in.CardMember) {
		return -1
	}
	switch s.Direction {
	case "in":
		if in.Amount <= 0 {
			return -1
		}
	case "out":
		if in.Amount >= 0 {
			return -1
		}
	}
	if a := s.Amount; a != nil {
		if a.Exact != nil && in.Amount != *a.Exact {
			return -1
		}
		if a.Min != nil && in.Amount < *a.Min {
			return -1
		}
		if a.Max != nil && in.Amount > *a.Max {
			return -1
		}
	}
	return n
}

// winners returns the matching rules with the best precedence:
// longest match first, then more conditions (SPEC.md §5.1).
func winners(rs []*rule, in Input) []*rule {
	var best []*rule
	bestLen, bestCond := -1, -1
	for _, r := range rs {
		n := r.matchLen(in)
		if n < 0 {
			continue
		}
		switch {
		case n > bestLen || (n == bestLen && r.conditions > bestCond):
			best, bestLen, bestCond = []*rule{r}, n, r.conditions
		case n == bestLen && r.conditions == bestCond:
			best = append(best, r)
		}
	}
	sort.Slice(best, func(i, j int) bool { return best[i].id < best[j].id })
	return best
}

// Category applies category rules.
func (e *Engine) Category(in Input) CategoryResult {
	w := winners(e.category, in)
	if len(w) == 0 {
		return CategoryResult{}
	}
	for _, r := range w[1:] {
		if r.category != w[0].category {
			ids := make([]string, len(w))
			for i, x := range w {
				ids[i] = x.id
			}
			return CategoryResult{Conflict: ids}
		}
	}
	return CategoryResult{Category: w[0].category, RuleID: w[0].id}
}

// Property applies property rules on top of the account's default property.
func (e *Engine) Property(in Input, defaultProperty string) PropertyResult {
	w := winners(e.property, in)
	if len(w) == 0 {
		return PropertyResult{Property: defaultProperty}
	}
	decided, approx, reason := "", false, ""
	var ids []string
	for _, r := range w {
		ids = append(ids, r.id)
		p := r.spec.Property
		if r.byAmount != nil {
			target, ok := r.nearest(in.Amount)
			if !ok {
				return PropertyResult{Property: defaultProperty, RuleID: r.id, Ambiguous: true,
					Reason: fmt.Sprintf("rule %s: amount %s is not within tolerance of any by_amount entry", r.id, in.Amount.BankString())}
			}
			p = r.byAmount[target]
			if target != in.Amount {
				approx = true
				reason = fmt.Sprintf("amount %s is close to %s (%s), rule %s", in.Amount.BankString(), target.BankString(), p, r.id)
			}
		}
		if decided != "" && p != decided {
			return PropertyResult{Property: defaultProperty, Ambiguous: true,
				Reason: "property rules disagree: " + strings.Join(ids, ", ")}
		}
		decided = p
	}
	return PropertyResult{Property: decided, RuleID: w[0].id, Approx: approx, Reason: reason}
}

// nearest returns the by_amount entry closest to amount, if it lies within
// that entry's tolerance window (exact match when no tolerance is set).
func (r *rule) nearest(amount core.Money) (core.Money, bool) {
	if _, ok := r.byAmount[amount]; ok {
		return amount, true
	}
	var best core.Money
	bestDist := core.Money(-1)
	for target := range r.byAmount {
		d := amount - target
		if d < 0 {
			d = -d
		}
		if d <= r.tolerance.window(target) && (bestDist < 0 || d < bestDist || (d == bestDist && target < best)) {
			best, bestDist = target, d
		}
	}
	return best, bestDist >= 0
}

// RuleIDs lists every rule id, category rules first, in file order.
func (e *Engine) RuleIDs() []string {
	var out []string
	for _, r := range e.category {
		out = append(out, r.id)
	}
	for _, r := range e.property {
		out = append(out, r.id)
	}
	return out
}

// MatchingRules returns the ids of every rule (category and property) whose
// pattern and conditions match, regardless of precedence. Used for lint/usage.
func (e *Engine) MatchingRules(in Input) []string {
	var out []string
	for _, r := range append(append([]*rule{}, e.category...), e.property...) {
		if r.matchLen(in) >= 0 {
			out = append(out, r.id)
		}
	}
	return out
}

func (r *rule) signature() string {
	s := r.spec
	pat := "m:" + r.literal
	if r.re != nil {
		pat = "r:" + s.Regex
	}
	acct := append([]string{}, s.Account...)
	sort.Strings(acct)
	amt := ""
	if a := s.Amount; a != nil {
		amt = fmt.Sprint(ptr(a.Exact), ptr(a.Min), ptr(a.Max))
	}
	return strings.Join([]string{pat, strings.Join(acct, ","), s.Direction, amt}, "|")
}

func ptr(m *core.Money) string {
	if m == nil {
		return "-"
	}
	return m.BankString()
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Usage counts, for each rule id, how many inputs its pattern and conditions
// match (ignoring precedence), plus how many inputs hit a category conflict.
func (e *Engine) Usage(inputs []Input) (perRule map[string]int, conflicts int) {
	perRule = map[string]int{}
	for _, id := range e.RuleIDs() {
		perRule[id] = 0
	}
	for _, in := range inputs {
		for _, id := range e.MatchingRules(in) {
			perRule[id]++
		}
		if len(e.Category(in).Conflict) > 0 {
			conflicts++
		}
	}
	return perRule, conflicts
}
