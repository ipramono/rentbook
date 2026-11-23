package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

type recRowJSON struct {
	Key         string    `json:"key"`
	Date        string    `json:"date"`
	Account     string    `json:"account"`
	Amount      moneyJSON `json:"amount"`
	Description string    `json:"description"`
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
	NeedsReview       int                 `json:"needsReview"`
	StaleDays         int                 `json:"staleDays"`
	NonDesignated     []nonDesignatedJSON `json:"nonDesignated"`
	UnmatchedCard     []recRowJSON        `json:"unmatchedCard"`
	UnmatchedChecking []recRowJSON        `json:"unmatchedChecking"`
	Pairs             []pairJSON          `json:"pairs"`
	Unpaid            []unpaidJSON        `json:"unpaid"`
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
	row := func(t core.Transaction) recRowJSON {
		return recRowJSON{Key: t.Key, Date: t.Date.Format(sheet.DateLayout), Account: label(t.AccountID), Amount: money(t.Amount), Description: t.DescriptionRaw}
	}
	rows := func(ts []core.Transaction) []recRowJSON {
		out := []recRowJSON{}
		for _, t := range ts {
			out = append(out, row(t))
		}
		return out
	}
	now := time.Now()
	rep := reconcile.Report(cfg, txns, q, now)
	asOf, running := rep.End, false
	if today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC); today.Before(rep.End) {
		asOf, running = today, true
	}
	out := reconcileJSON{
		Quarter: q.String(), End: rep.End.Format(sheet.DateLayout), AsOf: asOf.Format(sheet.DateLayout), Running: running, Matched: rep.Matched, NeedsReview: len(report.Unresolved(txns, q)),
		StaleDays: reconcile.StaleUnpaidDays, NonDesignated: []nonDesignatedJSON{}, UnmatchedCard: rows(rep.UnmatchedCard),
		UnmatchedChecking: rows(rep.UnmatchedChecking), Pairs: []pairJSON{}, Unpaid: []unpaidJSON{}, UnpairedTransfers: rows(rep.UnpairedTransfers),
	}
	for _, m := range rep.NonDesignated {
		out.NonDesignated = append(out.NonDesignated, nonDesignatedJSON{Card: row(m.Card), PaidBy: label(m.Checking.AccountID), PaidOn: m.Checking.Date.Format(sheet.DateLayout)})
	}
	for _, p := range rep.Pairs {
		pj := pairJSON{A: p.A, B: p.B, Opening: reconcile.Owes(p.A, p.B, p.Opening), Closing: reconcile.Owes(p.A, p.B, p.Closing), Settled: p.Closing == 0,
			Carried: reconcile.Owes(p.A, p.B, p.Opening), New: reconcile.Owes(p.A, p.B, p.New), Earlier: []originJSON{}, Entries: []entryJSON{}}
		quarters := make([]string, 0, len(p.Earlier))
		for q := range p.Earlier {
			quarters = append(quarters, q)
		}
		sort.Strings(quarters)
		for _, q := range quarters {
			pj.Earlier = append(pj.Earlier, originJSON{Quarter: q, Text: reconcile.Owes(p.A, p.B, p.Earlier[q])})
		}
		for _, e := range p.Entries {
			ej := entryJSON{Date: e.Date.Format(sheet.DateLayout), Kind: e.Kind, OwedBy: e.OwedBy, OwedTo: e.OwedTo, Amount: money(e.Amount), Note: e.Note}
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
