package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/store"
)

// maxBulk caps one bulk decision (a quarter has a few hundred rows).
const maxBulk = 500

type bulkReq struct {
	Keys     []string `json:"keys"`
	Category string   `json:"category"`
	Property string   `json:"property"`
}

type bulkResp struct {
	Cards   []cardJSON `json:"cards"`
	Summary string     `json:"summary"`
}

// handleBulkDecision sets category and property on several rows at once
// (owner decision 2026-11-23). Each row keeps its own month and note. It is
// all or nothing: an unknown or locked row refuses the whole request.
func (s *Server) handleBulkDecision(w http.ResponseWriter, r *http.Request) {
	var req bulkReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cat := core.Category(req.Category)
	switch {
	case len(req.Keys) == 0:
		writeErr(w, http.StatusBadRequest, errors.New("tick at least one row"))
		return
	case len(req.Keys) > maxBulk:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("at most %d rows at once", maxBulk))
		return
	case req.Category == "":
		writeErr(w, http.StatusBadRequest, errors.New("pick a category first"))
		return
	case !cat.Valid() || cat == core.DueToFrom:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("category %q can't be chosen", req.Category))
		return
	case !s.isProperty(req.Property):
		writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown property %q", req.Property))
		return
	}
	ctx := r.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	all, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	byKey := make(map[string]core.Transaction, len(all))
	for _, t := range all {
		byKey[t.Key] = t
	}
	seen := map[string]bool{}
	var rows []core.Transaction
	for _, k := range req.Keys {
		t, ok := byKey[k]
		if !ok {
			writeErr(w, http.StatusNotFound, fmt.Errorf("no transaction %q", k))
			return
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		period := ""
		if t.Period != t.Date.Format(core.PeriodLayout) {
			period = t.Period // keep the row's own month
		}
		if err := s.lockedErr(r, t, period); err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		rows = append(rows, t)
	}
	flags, err := s.opt.Store.Flags(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	now := time.Now()
	for _, t := range rows {
		period := ""
		if t.Period != t.Date.Format(core.PeriodLayout) {
			period = t.Period
		}
		if _, err := s.saveDecision(ctx, t, core.Decision{Key: t.Key, Category: cat, Property: req.Property, Period: period, Note: t.Note, DecidedAt: now}, flags); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	sum, err := categorize.Run(ctx, s.opt.Config, s.engine(), s.opt.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	after, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	newFlags, _ := s.opt.Store.Flags(ctx)
	out := bulkResp{Cards: []cardJSON{}, Summary: sum.String()}
	for _, t := range after {
		if seen[t.Key] {
			out.Cards = append(out.Cards, s.card(t, newFlags))
		}
	}
	writeJSON(w, http.StatusOK, out)
}
