package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
)

type cardJSON struct {
	Key            string    `json:"key"`
	AccountID      string    `json:"accountId"`
	CardMember     string    `json:"cardMember,omitempty"` // alias only (config card_members)
	Account        string    `json:"account"`
	Date           string    `json:"date"`
	Amount         moneyJSON `json:"amount"`
	Description    string    `json:"description"`
	Category       string    `json:"category"`
	CategorySource string    `json:"categorySource"`
	Property       string    `json:"property"`
	PropertySource string    `json:"propertySource"`
	Period         string    `json:"period"`
	Note           string    `json:"note,omitempty"`
	Reasons        []string  `json:"reasons"`
	Detail         string    `json:"detail,omitempty"`
	Flag           string    `json:"flag,omitempty"` // question, when flagged
	Flagged        bool      `json:"flagged"`
}

type reviewJSON struct {
	Quarter    string     `json:"quarter"`
	Filter     string     `json:"filter"`
	Cards      []cardJSON `json:"cards"`
	Needs      int        `json:"needs"`
	Flagged    int        `json:"flagged"`
	All        int        `json:"all"`
	Categories []string   `json:"categories"`         // what the owner may pick
	ClosedAt   string     `json:"closedAt,omitempty"` // the quarter is closed: rows are read-only
}

// pickable categories: Due To/From is derived, never picked (SPEC.md §3.1).
func pickable() []string {
	var out []string
	for _, c := range core.Pickable() {
		out = append(out, string(c))
	}
	return out
}

func (s *Server) card(t core.Transaction, flags map[string]core.Flag) cardJSON {
	a, _ := s.opt.Config.Account(t.AccountID)
	c := cardJSON{
		Key: t.Key, AccountID: t.AccountID, CardMember: t.CardMember, Account: a.SourceLabel, Date: t.Date.Format("01/02/2006"), Amount: money(t.Amount),
		Description: t.DescriptionRaw, Category: string(t.Category), CategorySource: t.CategorySource,
		Property: t.Property, PropertySource: t.PropertySource, Period: t.Period, Note: t.Note,
		Reasons: append([]string{}, t.ReviewReasons...), Detail: t.Detail,
	}
	if f, ok := flags[t.Key]; ok {
		c.Flagged, c.Flag = true, f.Question
	}
	return c
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	txns, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	q, err := quarterParam(r, txns)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	flags, err := s.opt.Store.Flags(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	qp := r.URL.Query()
	filter := qp.Get("filter")
	if filter == "" {
		filter = "needs"
	}
	if filter != "needs" && filter != "flagged" && filter != "all" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("filter must be needs, flagged or all"))
		return
	}
	prop, reason := qp.Get("property"), qp.Get("reason")
	inQ := report.InQuarter(txns, q)
	// keys=a,b,... shows just those rows, whatever quarter they're booked in
	// (Reconcile's "Show rows": a card share's charges may predate its payment).
	if ks := qp.Get("keys"); ks != "" {
		want := map[string]bool{}
		for _, k := range strings.Split(ks, ",") {
			want[k] = true
		}
		inQ = inQ[:0:0]
		for _, t := range txns {
			if want[t.Key] {
				inQ = append(inQ, t)
			}
		}
	}
	sort.SliceStable(inQ, func(i, j int) bool {
		if !inQ[i].Date.Equal(inQ[j].Date) {
			return inQ[i].Date.Before(inQ[j].Date)
		}
		return inQ[i].AccountID < inQ[j].AccountID
	})
	out := reviewJSON{Quarter: q.String(), Filter: filter, Cards: []cardJSON{}, Categories: pickable()}
	if closed, err := s.opt.Store.ClosedQuarters(ctx); err == nil {
		if at, ok := closed[q.String()]; ok {
			out.ClosedAt = at.Format("01/02/2006")
		}
	}
	for _, t := range inQ {
		_, flagged := flags[t.Key]
		out.All++
		if t.NeedsReview() {
			out.Needs++
		}
		if flagged {
			out.Flagged++
		}
		switch {
		case filter == "needs" && !t.NeedsReview():
			continue
		case filter == "flagged" && !flagged:
			continue
		case prop != "" && t.Property != prop:
			continue
		case reason != "" && !contains(t.ReviewReasons, reason):
			continue
		}
		out.Cards = append(out.Cards, s.card(t, flags))
	}
	writeJSON(w, http.StatusOK, out)
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

type decisionReq struct {
	Key      string `json:"key"`
	Category string `json:"category"`
	Property string `json:"property"`
	Period   string `json:"period"`
	Note     string `json:"note"`
}

type proposalJSON struct {
	Kind     string `json:"kind"` // category | property
	Rule     string `json:"rule"` // as it would be written in rules.yaml
	Match    string `json:"match"`
	Account  string `json:"account,omitempty"`
	Category string `json:"category,omitempty"`
	Property string `json:"property,omitempty"`
	Matched  int    `json:"matched"` // other stored rows the rule would decide
	Changed  int    `json:"changed"` // of those, how many would change
	Warning  string `json:"warning,omitempty"`
}

type decisionResp struct {
	Card      cardJSON       `json:"card"`
	Proposals []proposalJSON `json:"proposals"`
	Summary   string         `json:"summary"`
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) find(r *http.Request, key string) (core.Transaction, []core.Transaction, error) {
	txns, err := s.opt.Store.Transactions(r.Context(), store.Filter{})
	if err != nil {
		return core.Transaction{}, nil, err
	}
	for _, t := range txns {
		if t.Key == key {
			return t, txns, nil
		}
	}
	return core.Transaction{}, nil, fmt.Errorf("no transaction %q", key)
}

// handleDecision saves the owner's answer for one card, like accepting in
// `rentbook review`: the shown category and property are stored explicitly.
func (s *Server) handleDecision(w http.ResponseWriter, r *http.Request) {
	var req decisionReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cat := core.Category(req.Category)
	switch {
	case req.Category == "":
		writeErr(w, http.StatusBadRequest, errors.New("pick a category first"))
		return
	case !cat.Valid() || cat == core.DueToFrom:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("category %q can't be chosen", req.Category))
		return
	case !s.isProperty(req.Property):
		writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown property %q", req.Property))
		return
	case req.Period != "" && !core.ValidPeriod(req.Period):
		writeErr(w, http.StatusBadRequest, fmt.Errorf("month must look like 2025-12, got %q", req.Period))
		return
	}
	ctx := r.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	t, all, err := s.find(r, req.Key)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := s.lockedErr(r, t, req.Period); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	flags, err := s.opt.Store.Flags(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	d, err := s.saveDecision(ctx, t, core.Decision{Key: t.Key, Category: cat, Property: req.Property, Period: req.Period, Note: strings.TrimSpace(req.Note), DecidedAt: time.Now()}, flags)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	eng := s.engine()
	sum, err := categorize.Run(ctx, s.opt.Config, eng, s.opt.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	updated, _, err := s.find(r, t.Key)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	newFlags, _ := s.opt.Store.Flags(ctx)
	writeJSON(w, http.StatusOK, decisionResp{
		Card: s.card(updated, newFlags), Proposals: s.proposals(eng, t, d, all), Summary: sum.String(),
	})
}

// saveDecision stores an owner decision. Deciding a flagged row resolves the
// flag; its question is kept in the decision's note.
func (s *Server) saveDecision(ctx context.Context, before core.Transaction, d core.Decision, flags map[string]core.Flag) (core.Decision, error) {
	question := ""
	if f, ok := flags[d.Key]; ok {
		question = strings.TrimSpace(f.Question)
		if question == "" {
			question = "(flagged for the call)"
		}
		if q := strings.TrimSpace(f.Question); q != "" && !strings.Contains(d.Note, q) {
			d.Note = strings.TrimPrefix(strings.TrimSpace(strings.Join([]string{d.Note, "Discussed: " + q}, "; ")), "; ")
		}
		if err := s.opt.Store.ClearFlag(ctx, d.Key); err != nil {
			return d, err
		}
	}
	if err := s.opt.Store.SaveDecision(ctx, d); err != nil {
		return d, err
	}
	s.logDecision(before, d, question)
	return d, nil
}

func (s *Server) isProperty(code string) bool {
	for _, p := range s.opt.Config.Properties {
		if p.Code == code {
			return true
		}
	}
	return false
}

// proposals offers rules wherever the owner's answer differs from what rules
// alone give (the CLI's "save as rule?"), with an impact preview.
func (s *Server) proposals(eng *rules.Engine, t core.Transaction, d core.Decision, all []core.Transaction) []proposalJSON {
	in := rules.InputOf(t)
	acct, _ := s.opt.Config.Account(t.AccountID)
	var props []rules.Proposal
	if eng.Category(in).Category != d.Category {
		props = append(props, rules.ProposeCategory(eng, in, d.Category))
	}
	if pr := eng.Property(in, acct.DefaultProperty); pr.Ambiguous || pr.Property != d.Property {
		if p, ok := rules.ProposeProperty(eng, s.opt.Config, in, d.Property); ok {
			props = append(props, p)
		}
	}
	out := []proposalJSON{}
	for _, p := range props {
		out = append(out, s.previewJSON(eng, p, t.Key, all))
	}
	return out
}

func (s *Server) previewJSON(eng *rules.Engine, p rules.Proposal, exclude string, all []core.Transaction) proposalJSON {
	inputs := make([]rules.Input, 0, len(all))
	for _, x := range all {
		if x.Key != exclude {
			inputs = append(inputs, rules.InputOf(x))
		}
	}
	defaults := map[string]string{}
	for _, a := range s.opt.Config.Accounts {
		defaults[a.ID] = a.DefaultProperty
	}
	matched, changed := eng.Preview(p, inputs, defaults)
	pj := proposalJSON{Kind: p.Kind, Rule: rules.FormatSpec(p.Spec), Match: p.Spec.Match, Category: p.Spec.Category,
		Property: p.Spec.Property, Matched: matched, Changed: changed, Warning: p.Warning}
	if len(p.Spec.Account) > 0 {
		pj.Account = p.Spec.Account[0]
	}
	return pj
}

type ruleReq struct {
	Key      string `json:"key"`  // the card the rule came from (pattern must appear in it)
	Kind     string `json:"kind"` // category | property
	Match    string `json:"match"`
	Category string `json:"category"`
	Property string `json:"property"`
}

// proposalFor rebuilds a proposal from a (possibly edited) request.
func (s *Server) proposalFor(r *http.Request, eng *rules.Engine, req ruleReq) (rules.Proposal, core.Transaction, []core.Transaction, error) {
	t, all, err := s.find(r, req.Key)
	if err != nil {
		return rules.Proposal{}, t, nil, err
	}
	norm := core.NormalizeDescription(req.Match)
	if norm == "" || !strings.Contains(t.DescriptionNorm, norm) {
		return rules.Proposal{}, t, nil, errors.New("the pattern must appear in this transaction's description")
	}
	in := rules.InputOf(t)
	var p rules.Proposal
	switch req.Kind {
	case "category":
		c := core.Category(req.Category)
		if !c.Valid() || c == core.DueToFrom {
			return p, t, nil, fmt.Errorf("category %q can't be chosen", req.Category)
		}
		p = rules.ProposeCategory(eng, in, c)
	case "property":
		if !s.isProperty(req.Property) {
			return p, t, nil, fmt.Errorf("unknown property %q", req.Property)
		}
		var ok bool
		if p, ok = rules.ProposeProperty(eng, s.opt.Config, in, req.Property); !ok {
			return p, t, nil, errors.New("this account already defaults to that property; no rule needed")
		}
	default:
		return p, t, nil, errors.New("kind must be category or property")
	}
	p.Spec.Match = norm
	return p, t, all, nil
}

func (s *Server) handleRulePreview(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	eng := s.engine()
	p, t, all, err := s.proposalFor(r, eng, req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.previewJSON(eng, p, t.Key, all))
}

func (s *Server) handleAddRule(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	p, _, _, err := s.proposalFor(r, s.engine(), req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if s.opt.RulesPath == "" {
		writeErr(w, http.StatusInternalServerError, errors.New("no rules file configured"))
		return
	}
	eng, err := rules.AppendRule(s.opt.RulesPath, s.opt.Config, p, "added in the review UI "+time.Now().Format("2006-01-02"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.setEngine(eng)
	sum, err := categorize.Run(r.Context(), s.opt.Config, eng, s.opt.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.logRule(rules.FormatSpec(p.Spec))
	writeJSON(w, http.StatusOK, map[string]string{"rule": rules.FormatSpec(p.Spec), "summary": sum.String()})
}

type flagReq struct {
	Key      string `json:"key"`
	Question string `json:"question"`
}

func (s *Server) handleSetFlag(w http.ResponseWriter, r *http.Request) {
	var req flagReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := strings.TrimSpace(req.Question)
	if len(q) > 500 {
		writeErr(w, http.StatusBadRequest, errors.New("question too long (500 characters max)"))
		return
	}
	if err := s.opt.Store.SetFlag(r.Context(), core.Flag{Key: req.Key, Question: q, CreatedAt: time.Now()}); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"flagged": true})
}

func (s *Server) handleClearFlag(w http.ResponseWriter, r *http.Request) {
	if err := s.opt.Store.ClearFlag(r.Context(), r.PathValue("key")); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"flagged": false})
}
