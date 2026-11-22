// Package ai runs the optional AI suggestion step (SPEC.md §5.4): it picks
// rows no rule could categorize, redacts them, checks the owner's deny-list,
// and asks a Suggester. Network clients live in subpackages.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/redact"
	"github.com/ipramono/rentbook/internal/store"
)

// Request is everything a Suggester may see about one transaction. It never
// contains account ids or labels, account digits, balances, exact amounts, or
// the raw description.
type Request struct {
	Description  string   `json:"description"`   // redacted
	Direction    string   `json:"direction"`     // "in" | "out"
	AmountBucket string   `json:"amount_bucket"` // e.g. "$50-250"
	AccountType  string   `json:"account_type"`  // "checking" | "card"
	Property     string   `json:"property"`      // property code, e.g. "SP"
	Categories   []string `json:"categories"`    // allowed answers
}

// Suggestion is a Suggester's answer.
type Suggestion struct {
	Category   string  `json:"category"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

// Suggester proposes a category for one redacted transaction.
type Suggester interface {
	Suggest(ctx context.Context, r Request) (Suggestion, error)
	Model() string
}

// Categories are the answers a Suggester may give (Due To/From is derived, never suggested).
func Categories() []string {
	var out []string
	for _, c := range core.Pickable() {
		out = append(out, string(c))
	}
	return out
}

// AmountBucket coarsens an amount so the exact figure is never sent.
func AmountBucket(m core.Money) string {
	c := int64(m)
	if c < 0 {
		c = -c
	}
	switch {
	case c < 5000:
		return "under $50"
	case c < 25000:
		return "$50-250"
	case c < 100000:
		return "$250-1,000"
	case c < 500000:
		return "$1,000-5,000"
	default:
		return "over $5,000"
	}
}

// BuildRequest turns a stored transaction into a redacted Request.
func BuildRequest(cfg *config.Config, t core.Transaction) Request {
	acct, _ := cfg.Account(t.AccountID)
	dir := "out"
	if t.Amount > 0 {
		dir = "in"
	}
	return Request{
		Description: redact.Description(t.DescriptionNorm), Direction: dir, AmountBucket: AmountBucket(t.Amount),
		AccountType: acct.Type, Property: t.Property, Categories: Categories(),
	}
}

// Marshal encodes a request as the exact JSON a Suggester sends, without
// HTML escaping (so placeholders read as <PERSON>, not \u003cPERSON\u003e).
func Marshal(r Request) (string, error) { return marshal(r) }

func marshal(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// Eligible reports whether a row should be sent: no rule matched (and no
// conflict or ambiguity), no owner decision, no saved suggestion.
func Eligible(t core.Transaction, decided, suggested bool) bool {
	return !decided && !suggested && len(t.ReviewReasons) == 1 && t.ReviewReasons[0] == core.ReasonNoRule
}

// Result reports a run.
type Result struct {
	Eligible int
	Sent     int
	Saved    int
	Blocked  int      // stopped by the deny-list
	Invalid  int      // answer was not an allowed category
	Errors   []string // per-row API errors (the run continues)
	Previews []string // dry run: the exact JSON that would be sent
}

// Options controls a run.
type Options struct {
	Quarter *core.Quarter // nil = all quarters
	MaxRows int
	DryRun  bool // build and show requests, send nothing
}

// Run sends eligible rows to s and saves valid suggestions. deny must be
// non-nil: the guard is mandatory.
func Run(ctx context.Context, cfg *config.Config, st store.Store, s Suggester, deny *redact.DenyList, opt Options) (Result, error) {
	if deny == nil {
		return Result{}, fmt.Errorf("ai: a deny-list is required")
	}
	txns, err := st.Transactions(ctx, store.Filter{})
	if err != nil {
		return Result{}, err
	}
	decisions, err := st.Decisions(ctx)
	if err != nil {
		return Result{}, err
	}
	saved, err := st.Suggestions(ctx)
	if err != nil {
		return Result{}, err
	}
	allowed := map[string]bool{}
	for _, c := range Categories() {
		allowed[c] = true
	}
	var r Result
	for _, t := range txns {
		if opt.Quarter != nil && !opt.Quarter.Contains(t.Period) {
			continue
		}
		_, decided := decisions[t.Key]
		_, suggested := saved[t.Key]
		if !Eligible(t, decided, suggested) {
			continue
		}
		r.Eligible++
		if r.Sent+r.Blocked >= opt.MaxRows && opt.MaxRows > 0 {
			continue
		}
		req := BuildRequest(cfg, t)
		req.Description = deny.Mask(req.Description) // bank-derived: mask deny-listed terms
		payload, err := Marshal(req)
		if err != nil {
			return r, err
		}
		if file, n, hit := deny.HitWhere(payload); hit {
			r.Blocked++
			if file == "" {
				file = "the deny-list"
			}
			r.Errors = append(r.Errors, fmt.Sprintf("%s: not sent, still contains the entry on line %d of %s after redaction", t.Date.Format("01/02/2006"), n, file))
			continue
		}
		if opt.DryRun {
			r.Sent++
			r.Previews = append(r.Previews, payload)
			continue
		}
		r.Sent++
		sg, err := s.Suggest(ctx, req)
		if err != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("%s: %v", t.Date.Format("01/02/2006"), err))
			continue
		}
		if !allowed[sg.Category] {
			r.Invalid++
			continue
		}
		conf := min(max(sg.Confidence, 0), 1)
		reason := strings.TrimSpace(sg.Reason)
		if len(reason) > 140 {
			reason = reason[:140]
		}
		if err := st.SaveSuggestion(ctx, core.Suggestion{
			Key: t.Key, Category: core.Category(sg.Category), Confidence: conf, Reason: reason,
			Model: s.Model(), CreatedAt: time.Now(),
		}); err != nil {
			return r, err
		}
		r.Saved++
	}
	return r, nil
}
