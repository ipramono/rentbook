package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/reconcile"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/sheet"
	"github.com/ipramono/rentbook/internal/store"
)

type totalJSON struct {
	Category string    `json:"category"`
	Amount   moneyJSON `json:"amount"`
}

type exportPropertyJSON struct {
	Code       string      `json:"code"`
	Name       string      `json:"name"`
	Partial    bool        `json:"partial"`
	ScopeLabel string      `json:"scopeLabel,omitempty"`
	Rows       int         `json:"rows"`
	TSV        string      `json:"tsv"` // paste at B5: Date..Category, no header, no totals
	Net        moneyJSON   `json:"net"`
	Totals     []totalJSON `json:"totals"`
}

type lateItemJSON struct {
	BelongsTo   string    `json:"belongsTo"`
	Property    string    `json:"property"`
	Date        string    `json:"date"`
	Description string    `json:"description"`
	Amount      moneyJSON `json:"amount"`
	Category    string    `json:"category"`
	Source      string    `json:"source"`
}

type exportJSON struct {
	Quarter     string               `json:"quarter"`
	NeedsReview int                  `json:"needsReview"`
	Issues      int                  `json:"issues"` // reconciliation items to look at
	ClosedAt    string               `json:"closedAt,omitempty"`
	ReopenedAt  string               `json:"reopenedAt,omitempty"`
	Properties  []exportPropertyJSON `json:"properties"`
	LateItems   []lateItemJSON       `json:"lateItems"`
}

// tsvCell keeps a value on one sheet cell when pasted.
func tsvCell(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)), " ")
}

// LedgerTSV renders ledger rows as tab-separated lines in the sheet's column
// order (B..H), the same values as the CSV export.
func ledgerTSV(rows []report.LedgerRow) string {
	var b strings.Builder
	for _, r := range rows {
		ignore := "FALSE"
		if r.Ignore {
			ignore = "TRUE"
		}
		b.WriteString(strings.Join([]string{
			r.Date.Format(sheet.DateLayout), tsvCell(r.Description), r.Amount.SheetString(), ignore, tsvCell(r.Notes), tsvCell(r.Source), string(r.Category),
		}, "\t"))
		b.WriteString("\n")
	}
	return b.String()
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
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
	closed, err := s.opt.Store.ClosedQuarters(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	reopened, err := s.opt.Store.Reopened(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg := s.opt.Config
	out := exportJSON{Quarter: q.String(), NeedsReview: len(report.Unresolved(txns, q)), Issues: reconcile.IssueCount(cfg, txns, q, time.Now(), s.explainedKeys(r)),
		Properties: []exportPropertyJSON{}, LateItems: []lateItemJSON{}}
	if at, ok := closed[q.String()]; ok {
		out.ClosedAt = at.Format(sheet.DateLayout)
	}
	if at, ok := reopened[q.String()]; ok {
		out.ReopenedAt = at.Format(sheet.DateLayout)
	}
	for _, p := range cfg.Properties {
		rows := report.Ledger(cfg, txns, q, p.Code)
		totals := report.Totals(rows)
		ep := exportPropertyJSON{Code: p.Code, Name: p.Name, Partial: p.Scope == "partial", ScopeLabel: p.ScopeLabel, Rows: len(rows), TSV: ledgerTSV(rows), Totals: []totalJSON{}}
		var net core.Money
		for _, c := range core.PnLCategories {
			net += totals[c]
			ep.Totals = append(ep.Totals, totalJSON{Category: string(c), Amount: money(totals[c])})
		}
		ep.Net = money(net)
		out.Properties = append(out.Properties, ep)
	}
	isClosed := map[string]bool{}
	for k := range closed {
		isClosed[k] = true
	}
	for _, t := range report.LateItems(txns, q, isClosed) {
		bq, _ := core.QuarterOf(t.Period)
		a, _ := cfg.Account(t.AccountID)
		out.LateItems = append(out.LateItems, lateItemJSON{BelongsTo: bq.String(), Property: t.Property, Date: t.Date.Format(sheet.DateLayout),
			Description: t.DescriptionRaw, Amount: money(t.Amount), Category: string(t.Category), Source: a.SourceLabel})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleClose(w http.ResponseWriter, r *http.Request) {
	q, err := core.ParseQuarter(r.PathValue("quarter"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	txns, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if n := len(report.Unresolved(txns, q)); n > 0 {
		writeErr(w, http.StatusConflict, errors.New(plural(n, "row")+" in "+q.String()+" still need review; decide them before closing"))
		return
	}
	closed, err := s.opt.Store.ClosedQuarters(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if _, ok := closed[q.String()]; ok {
		writeErr(w, http.StatusConflict, errors.New(q.String()+" is already closed"))
		return
	}
	if err := s.opt.Store.CloseQuarter(ctx, q, time.Now()); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.logEvent("closed " + q.String())
	writeJSON(w, http.StatusOK, map[string]string{"quarter": q.String()})
}

func (s *Server) handleReopen(w http.ResponseWriter, r *http.Request) {
	q, err := core.ParseQuarter(r.PathValue("quarter"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.opt.Store.ReopenQuarter(ctx, q, time.Now()); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.logEvent("reopened " + q.String())
	// Rows frozen while closed now follow rules and payment matching again.
	if _, err := categorize.Run(ctx, s.opt.Config, s.engine(), s.opt.Store); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"quarter": q.String()})
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// lockedErr reports why a row can't be changed: its quarter is closed.
func (s *Server) lockedErr(r *http.Request, t core.Transaction, newPeriod string) error {
	closed, err := s.opt.Store.ClosedQuarters(r.Context())
	if err != nil {
		return err
	}
	if newPeriod == "" {
		newPeriod = t.Date.Format(core.PeriodLayout)
	}
	for _, p := range []string{t.Period, newPeriod} {
		if q, locked := report.LockedBy(t, p, closed); locked {
			return errors.New(q + " is closed; reopen it on Export & close to change this row")
		}
	}
	return nil
}

// explainedKeys returns the transaction keys of reconcile items the owner
// marked as explained.
func (s *Server) explainedKeys(r *http.Request) map[string]bool {
	ex, err := s.opt.Store.Explanations(r.Context())
	out := map[string]bool{}
	if err != nil {
		return out
	}
	for k := range ex {
		out[k] = true
	}
	return out
}
