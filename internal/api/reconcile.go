package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

type explainedJSON struct {
	Note string `json:"note"`
	At   string `json:"at"`
}

type recRowJSON struct {
	Key         string         `json:"key"`
	Quarter     string         `json:"quarter"` // where the row is booked (for "Open in Review")
	Explained   *explainedJSON `json:"explained,omitempty"`
	Date        string         `json:"date"`
	Account     string         `json:"account"`
	Amount      moneyJSON      `json:"amount"`
	Description string         `json:"description"`
}

type nonDesignatedJSON struct {
	Card   recRowJSON `json:"card"`
	PaidBy string     `json:"paidBy"`
	PaidOn string     `json:"paidOn"`
}

type entryJSON struct {
	Date        string    `json:"date"`
	ChargesFrom string    `json:"chargesFrom,omitempty"` // card shares: when the covered charges were made
	ChargesTo   string    `json:"chargesTo,omitempty"`
	Kind        string    `json:"kind"`
	OwedBy      string    `json:"owedBy"`
	OwedTo      string    `json:"owedTo"`
	Amount      moneyJSON `json:"amount"`
	Note        string    `json:"note"`
	Keys        []string  `json:"keys"` // the rows behind the entry ("Show rows")
	// Transfers: the owner marked it not a debt (an explanation on one of
	// its rows); it counts toward no balance.
	NotDebt *explainedJSON `json:"notDebt,omitempty"`
}

type pairJSON struct {
	A       string       `json:"a"`
	B       string       `json:"b"`
	Opening string       `json:"opening"` // e.g. "SP owes WW $10.00" or "settled"
	Closing string       `json:"closing"`
	Settled bool         `json:"settled"` // closing balance is zero
	Carried string       `json:"carried"` // the opening balance, "settled" when zero
	New     string       `json:"new"`     // net of this quarter's entries
	Earlier []originJSON `json:"earlier"` // where the carried balance came from
	Entries []entryJSON  `json:"entries"`
}

type originJSON struct {
	Quarter string `json:"quarter"`
	Text    string `json:"text"` // e.g. "SP owes FK $408.14"
}

type unpaidJSON struct {
	Account  string    `json:"account"`
	Property string    `json:"property"`
	Amount   moneyJSON `json:"amount"`
	Since    string    `json:"since"`
	Stale    bool      `json:"stale"`
}

type reconcileJSON struct {
	Quarter           string              `json:"quarter"`
	End               string              `json:"end"`
	AsOf              string              `json:"asOf"`    // card shares are aged as of this date
	Running           bool                `json:"running"` // the quarter isn't over yet
	Matched           int                 `json:"matched"`
	Reversed          int                 `json:"reversed"` // cancelled or returned payments, set aside
	Open              int                 `json:"open"`     // things to check, not counting explained ones
	NeedsReview       int                 `json:"needsReview"`
	StaleDays         int                 `json:"staleDays"`
	NonDesignated     []nonDesignatedJSON `json:"nonDesignated"`
	UnmatchedCard     []recRowJSON        `json:"unmatchedCard"`
	UnmatchedChecking []recRowJSON        `json:"unmatchedChecking"`
	Pairs             []pairJSON          `json:"pairs"`
	Unpaid            []unpaidJSON        `json:"unpaid"`
	PaidSince         int                 `json:"paidSince"` // finished quarter: shares unpaid at its end, paid since
	UnpairedTransfers []recRowJSON        `json:"unpairedTransfers"`
}

// handleReconcile is the Reconcile screen (view only, owner decision
// 2026-11-23): the same report as `rentbook reconcile`.
func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	txns, err := s.opt.Store.Transactions(r.Context(), store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	q, err := quarterParam(r, txns)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cfg := s.opt.Config
	label := func(id string) string { a, _ := cfg.Account(id); return a.SourceLabel }
	explained, err := s.opt.Store.Explanations(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	row := func(t core.Transaction) recRowJSON {
		rj := recRowJSON{Key: t.Key, Date: t.Date.Format(sheet.DateLayout), Account: label(t.AccountID), Amount: money(t.Amount), Description: t.DescriptionRaw}
		if bq, err := core.QuarterOf(t.Period); err == nil {
			rj.Quarter = bq.String()
		}
		if e, ok := explained[t.Key]; ok {
			rj.Explained = &explainedJSON{Note: e.Note, At: e.At.Format(sheet.DateLayout)}
		}
		return rj
	}
	rows := func(ts []core.Transaction) []recRowJSON {
		out := []recRowJSON{}
		for _, t := range ts {
			out = append(out, row(t))
		}
		return out
	}
	now := time.Now()
	explainedSet := map[string]bool{}
	for k := range explained {
		explainedSet[k] = true
	}
	rep := reconcile.Report(cfg, txns, q, now, explainedSet)
	asOf, running := rep.End, false
	if today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC); today.Before(rep.End) {
		asOf, running = today, true
	}
	out := reconcileJSON{
		Quarter: q.String(), End: rep.End.Format(sheet.DateLayout), AsOf: asOf.Format(sheet.DateLayout), Running: running, Matched: rep.Matched, Reversed: rep.Reversed, PaidSince: rep.PaidSince, NeedsReview: len(report.Unresolved(txns, q)),
		StaleDays: reconcile.StaleUnpaidDays, Open: rep.OpenCount(explainedSet), NonDesignated: []nonDesignatedJSON{}, UnmatchedCard: rows(rep.UnmatchedCard),
		UnmatchedChecking: rows(rep.UnmatchedChecking), Pairs: []pairJSON{}, Unpaid: []unpaidJSON{}, UnpairedTransfers: rows(rep.UnpairedTransfers),
	}
	for _, m := range rep.NonDesignated {
		out.NonDesignated = append(out.NonDesignated, nonDesignatedJSON{Card: row(m.Card), PaidBy: label(m.Checking.AccountID), PaidOn: m.Checking.Date.Format(sheet.DateLayout)})
	}
	// Sentences use property names; A, B and entry fields keep codes.
	names := map[string]string{}
	for _, pr := range cfg.Properties {
		names[pr.Code] = pr.Name
	}
	name := func(code string) string {
		if n := names[code]; n != "" {
			return n
		}
		return code
	}
	// Entry notes are built with codes ("WW's charges", "FK transferred to SP").
	codeRE := regexp.MustCompile(`\b[A-Z0-9]+\b`)
	nameNote := func(s string) string {
		return codeRE.ReplaceAllStringFunc(s, func(w string) string {
			if n := names[w]; n != "" {
				return n
			}
			return w
		})
	}
	for _, p := range rep.Pairs {
		owes := func(n core.Money) string { return reconcile.Owes(name(p.A), name(p.B), n) }
		pj := pairJSON{A: p.A, B: p.B, Opening: owes(p.Opening), Closing: owes(p.Closing), Settled: p.Closing == 0,
			Carried: owes(p.Opening), New: owes(p.New), Earlier: []originJSON{}, Entries: []entryJSON{}}
		quarters := make([]string, 0, len(p.Earlier))
		for q := range p.Earlier {
			quarters = append(quarters, q)
		}
		sort.Strings(quarters)
		for _, q := range quarters {
			pj.Earlier = append(pj.Earlier, originJSON{Quarter: q, Text: owes(p.Earlier[q])})
		}
		for _, e := range p.Entries {
			ej := entryJSON{Date: e.Date.Format(sheet.DateLayout), Kind: e.Kind, OwedBy: e.OwedBy, OwedTo: e.OwedTo, Amount: money(e.Amount), Note: nameNote(e.Note), Keys: e.Keys}
			if e.NotDebt {
				for _, k := range e.Keys {
					if x, ok := explained[k]; ok {
						ej.NotDebt = &explainedJSON{Note: x.Note, At: x.At.Format(sheet.DateLayout)}
						break
					}
				}
			}
			if !e.ChargesFrom.IsZero() {
				ej.ChargesFrom, ej.ChargesTo = e.ChargesFrom.Format(sheet.DateLayout), e.ChargesTo.Format(sheet.DateLayout)
			}
			pj.Entries = append(pj.Entries, ej)
		}
		out.Pairs = append(out.Pairs, pj)
	}
	for _, u := range rep.Unpaid {
		out.Unpaid = append(out.Unpaid, unpaidJSON{Account: label(u.AccountID), Property: u.Property, Amount: money(u.Amount), Since: u.Oldest.Format(sheet.DateLayout), Stale: u.Stale})
	}
	writeJSON(w, http.StatusOK, out)
}

type explainReq struct {
	Key  string `json:"key"`
	Note string `json:"note"`
}

// maxExplainNote keeps explanations short; they're shown in lists.
const maxExplainNote = 300

// handleExplain marks a reconcile item as explained: correct, with the other
// side outside the imported accounts (owner decision 2026-11-23). It is kept
// and shown, never hidden, and can be undone.
func (s *Server) handleExplain(w http.ResponseWriter, r *http.Request) {
	var req explainReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	note := strings.TrimSpace(req.Note)
	switch {
	case note == "":
		writeErr(w, http.StatusBadRequest, errors.New("write a short note: why is this fine?"))
		return
	case len(note) > maxExplainNote:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("keep the note under %d characters", maxExplainNote))
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	t, _, err := s.find(r, req.Key)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := s.opt.Store.SetExplanation(r.Context(), core.Explanation{Key: t.Key, Note: note, At: time.Now()}); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.logEvent(fmt.Sprintf("marked as explained: %s %s %s (%s)", t.Date.Format(sheet.DateLayout), t.Amount.SheetString(), strings.Join(strings.Fields(t.DescriptionRaw), " "), note))
	writeJSON(w, http.StatusOK, map[string]bool{"explained": true})
}

func (s *Server) handleUnexplain(w http.ResponseWriter, r *http.Request) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	t, _, err := s.find(r, r.PathValue("key"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err := s.opt.Store.ClearExplanation(r.Context(), t.Key); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.logEvent(fmt.Sprintf("explanation removed: %s %s %s", t.Date.Format(sheet.DateLayout), t.Amount.SheetString(), strings.Join(strings.Fields(t.DescriptionRaw), " ")))
	writeJSON(w, http.StatusOK, map[string]bool{"explained": false})
}
