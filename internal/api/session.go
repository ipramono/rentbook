package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

// session records what happened since `rentbook serve` started, for the
// session summary (SPEC.md §17.4.6). It lives in memory only: it holds real
// data and is shown to the owner, never written anywhere.
type session struct {
	mu        sync.Mutex
	order     []string                    // decision keys, first decided first
	decisions map[string]*sessionDecision // by key
	rules     []string
	events    []sessionEvent
	baseline  map[totalsKey]core.Money // P&L totals when the server started
}

type sessionDecision struct {
	Row             core.Transaction // as it was before the first decision this session
	Category        core.Category
	Property        string
	Period          string
	Note            string
	At              time.Time
	FlagQuestion    string // a "discuss on call" flag this decision resolved
	BeforeCategory  core.Category
	BeforeProperty  string
	BeforeWasReview bool
}

type sessionEvent struct {
	At   time.Time
	Text string
}

type totalsKey struct {
	Quarter, Property string
	Category          core.Category
}

// totalsOf returns every quarter's P&L totals per property and category.
func totalsOf(s *Server, txns []core.Transaction) map[totalsKey]core.Money {
	out := map[totalsKey]core.Money{}
	seen := map[core.Quarter]bool{}
	for _, t := range txns {
		if q, err := core.QuarterOf(t.Period); err == nil {
			seen[q] = true
		}
	}
	for q := range seen {
		for _, p := range s.opt.Config.Properties {
			for c, v := range report.Totals(report.Ledger(s.opt.Config, txns, q, p.Code)) {
				if c.IsPnL() && v != 0 {
					out[totalsKey{q.String(), p.Code, c}] = v
				}
			}
		}
	}
	return out
}

func (s *Server) startSession() {
	s.sess = &session{decisions: map[string]*sessionDecision{}}
	if s.opt.Store == nil {
		return
	}
	if txns, err := s.opt.Store.Transactions(context.Background(), store.Filter{}); err == nil {
		s.sess.baseline = totalsOf(s, txns)
	}
}

func (s *Server) logDecision(before core.Transaction, d core.Decision, flagQuestion string) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	e, ok := s.sess.decisions[d.Key]
	if !ok {
		e = &sessionDecision{Row: before, BeforeCategory: before.Category, BeforeProperty: before.Property, BeforeWasReview: before.NeedsReview()}
		s.sess.decisions[d.Key] = e
		s.sess.order = append(s.sess.order, d.Key)
	}
	e.Category, e.Property, e.Period, e.Note, e.At = d.Category, d.Property, d.Period, d.Note, d.DecidedAt
	if flagQuestion != "" {
		e.FlagQuestion = flagQuestion
	}
}

func (s *Server) logRule(rule string) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	s.sess.rules = append(s.sess.rules, rule)
}

func (s *Server) logEvent(text string) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	s.sess.events = append(s.sess.events, sessionEvent{At: time.Now(), Text: text})
}

type summaryDecisionJSON struct {
	Date        string    `json:"date"`
	Account     string    `json:"account"`
	Description string    `json:"description"`
	Amount      moneyJSON `json:"amount"`
	Quarter     string    `json:"quarter"`
	Before      string    `json:"before"` // "Admin · SP", or "needs review"
	After       string    `json:"after"`
	Note        string    `json:"note,omitempty"`
	Flag        string    `json:"flag,omitempty"` // the flag question it resolved
}

type summaryFlagJSON struct {
	Quarter     string    `json:"quarter"`
	Date        string    `json:"date"`
	Description string    `json:"description"`
	Amount      moneyJSON `json:"amount"`
	Question    string    `json:"question"`
}

type summaryTotalJSON struct {
	Quarter  string    `json:"quarter"`
	Property string    `json:"property"`
	Category string    `json:"category"`
	Before   moneyJSON `json:"before"`
	After    moneyJSON `json:"after"`
	Change   moneyJSON `json:"change"`
}

type summaryJSON struct {
	Started   string                `json:"started"`
	Decisions []summaryDecisionJSON `json:"decisions"`
	Rules     []string              `json:"rules"`
	Events    []string              `json:"events"`
	OpenFlags []summaryFlagJSON     `json:"openFlags"`
	Totals    []summaryTotalJSON    `json:"totals"`
	Text      string                `json:"text"` // for Copy
}

func catProp(c core.Category, p string) string {
	if c == "" {
		c = "(no category)"
	}
	if p == "" {
		return string(c)
	}
	return string(c) + " · " + p
}

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	txns, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	flags, err := s.opt.Store.Flags(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg := s.opt.Config
	label := func(id string) string { a, _ := cfg.Account(id); return a.SourceLabel }
	quarterOf := func(period string) string {
		q, err := core.QuarterOf(period)
		if err != nil {
			return ""
		}
		return q.String()
	}
	out := summaryJSON{Started: s.started.Format("01/02/2006 3:04 PM"), Decisions: []summaryDecisionJSON{}, Rules: []string{}, Events: []string{}, OpenFlags: []summaryFlagJSON{}, Totals: []summaryTotalJSON{}}

	s.sess.mu.Lock()
	for _, k := range s.sess.order {
		e := s.sess.decisions[k]
		before := catProp(e.BeforeCategory, e.BeforeProperty)
		if e.BeforeWasReview {
			before = "needed review"
			if e.BeforeCategory != "" {
				before += " (" + catProp(e.BeforeCategory, e.BeforeProperty) + ")"
			}
		}
		after := catProp(e.Category, e.Property)
		if e.Period != "" {
			after += ", month " + e.Period
		}
		period := e.Period
		if period == "" {
			period = e.Row.Date.Format(core.PeriodLayout)
		}
		out.Decisions = append(out.Decisions, summaryDecisionJSON{Date: e.Row.Date.Format(sheet.DateLayout), Account: label(e.Row.AccountID),
			Description: e.Row.DescriptionRaw, Amount: money(e.Row.Amount), Quarter: quarterOf(period), Before: before, After: after, Note: e.Note, Flag: e.FlagQuestion})
	}
	out.Rules = append(out.Rules, s.sess.rules...)
	for _, ev := range s.sess.events {
		out.Events = append(out.Events, ev.At.Format("3:04 PM")+"  "+ev.Text)
	}
	baseline := s.sess.baseline
	s.sess.mu.Unlock()

	for _, t := range txns {
		if f, ok := flags[t.Key]; ok {
			out.OpenFlags = append(out.OpenFlags, summaryFlagJSON{Quarter: quarterOf(t.Period), Date: t.Date.Format(sheet.DateLayout), Description: t.DescriptionRaw, Amount: money(t.Amount), Question: f.Question})
		}
	}
	now := totalsOf(s, txns)
	keys := map[totalsKey]bool{}
	for k := range baseline {
		keys[k] = true
	}
	for k := range now {
		keys[k] = true
	}
	for k := range keys {
		if b, a := baseline[k], now[k]; a != b {
			out.Totals = append(out.Totals, summaryTotalJSON{Quarter: k.Quarter, Property: k.Property, Category: string(k.Category), Before: money(b), After: money(a), Change: money(a - b)})
		}
	}
	sort.Slice(out.Totals, func(i, j int) bool {
		a, b := out.Totals[i], out.Totals[j]
		if a.Quarter != b.Quarter {
			return a.Quarter < b.Quarter
		}
		if a.Property != b.Property {
			return a.Property < b.Property
		}
		return a.Category < b.Category
	})
	out.Text = summaryText(out)
	writeJSON(w, http.StatusOK, out)
}

// summaryText is the copyable version: plain text for meeting notes or an
// email to partners.
func summaryText(s summaryJSON) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Bookkeeping session (since %s)\n", s.Started)
	fmt.Fprintf(&b, "\nDecisions (%d):\n", len(s.Decisions))
	if len(s.Decisions) == 0 {
		b.WriteString("- none\n")
	}
	for _, d := range s.Decisions {
		fmt.Fprintf(&b, "- %s %s %s %s: %s -> %s", d.Date, d.Account, d.Amount.Text, strings.Join(strings.Fields(d.Description), " "), d.Before, d.After)
		if d.Note != "" {
			fmt.Fprintf(&b, " (note: %s)", d.Note)
		}
		b.WriteString("\n")
	}
	if len(s.Rules) > 0 {
		fmt.Fprintf(&b, "\nRules added (%d):\n", len(s.Rules))
		for _, r := range s.Rules {
			fmt.Fprintf(&b, "- %s\n", r)
		}
	}
	if len(s.Events) > 0 {
		b.WriteString("\nAlso:\n")
		for _, e := range s.Events {
			fmt.Fprintf(&b, "- %s\n", e)
		}
	}
	fmt.Fprintf(&b, "\nStill open for discussion (%d):\n", len(s.OpenFlags))
	if len(s.OpenFlags) == 0 {
		b.WriteString("- none\n")
	}
	for _, f := range s.OpenFlags {
		fmt.Fprintf(&b, "- %s %s %s: %s\n", f.Date, f.Amount.Text, strings.Join(strings.Fields(f.Description), " "), f.Question)
	}
	if len(s.Totals) > 0 {
		fmt.Fprintf(&b, "\nTotals that changed:\n")
		for _, t := range s.Totals {
			fmt.Fprintf(&b, "- %s %s %s: %s -> %s (%s)\n", t.Quarter, t.Property, t.Category, t.Before.Text, t.After.Text, t.Change.Text)
		}
	}
	return b.String()
}
