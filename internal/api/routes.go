package api

import (
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/store"
)

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/import", s.handleImport)
	mux.HandleFunc("GET /api/year", s.handleYear)
	mux.HandleFunc("GET /api/review", s.handleReview)
	mux.HandleFunc("POST /api/decisions", s.handleDecision)
	mux.HandleFunc("POST /api/decisions/bulk", s.handleBulkDecision)
	mux.HandleFunc("POST /api/rules/preview", s.handleRulePreview)
	mux.HandleFunc("POST /api/rules", s.handleAddRule)
	mux.HandleFunc("POST /api/flags", s.handleSetFlag)
	mux.HandleFunc("DELETE /api/flags/{key}", s.handleClearFlag)
	mux.HandleFunc("POST /api/ai/ask/preview", s.handleAskPreview)
	mux.HandleFunc("POST /api/ai/ask", s.handleAsk)
	mux.HandleFunc("GET /api/context", s.handleContext)
	mux.HandleFunc("GET /api/export", s.handleExport)
	mux.HandleFunc("GET /api/reconcile", s.handleReconcile)
	mux.HandleFunc("POST /api/reconcile/explain", s.handleExplain)
	mux.HandleFunc("DELETE /api/reconcile/explain/{key}", s.handleUnexplain)
	mux.HandleFunc("GET /api/summary", s.handleSummary)
	mux.HandleFunc("POST /api/quarters/{quarter}/close", s.handleClose)
	mux.HandleFunc("POST /api/quarters/{quarter}/reopen", s.handleReopen)
}

type propertyJSON struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	Partial    bool   `json:"partial"`
	ScopeLabel string `json:"scopeLabel,omitempty"`
}

type accountJSON struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Type            string `json:"type"`
	DefaultProperty string `json:"defaultProperty"`
}

type metaJSON struct {
	Entity     string         `json:"entity"`
	Properties []propertyJSON `json:"properties"`
	Accounts   []accountJSON  `json:"accounts"`
	Quarters   []string       `json:"quarters"` // with data, newest first
	Latest     string         `json:"latest"`
	AIEnabled  bool           `json:"aiEnabled"`
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	cfg := s.opt.Config
	m := metaJSON{Entity: cfg.Entity.Name, AIEnabled: cfg.AI.Enabled, Properties: []propertyJSON{}, Accounts: []accountJSON{}, Quarters: []string{}}
	for _, p := range cfg.Properties {
		m.Properties = append(m.Properties, propertyJSON{Code: p.Code, Name: p.Name, Partial: p.Scope == "partial", ScopeLabel: p.ScopeLabel})
	}
	for _, a := range cfg.Accounts {
		m.Accounts = append(m.Accounts, accountJSON{ID: a.ID, Label: a.SourceLabel, Type: a.Type, DefaultProperty: a.DefaultProperty})
	}
	txns, err := s.opt.Store.Transactions(r.Context(), store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	seen := map[string]bool{}
	for _, t := range txns {
		if q, err := core.QuarterOf(t.Period); err == nil && !seen[q.String()] {
			seen[q.String()] = true
			m.Quarters = append(m.Quarters, q.String())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(m.Quarters)))
	if len(m.Quarters) > 0 {
		m.Latest = m.Quarters[0]
	}
	writeJSON(w, http.StatusOK, m)
}

type accountStatusJSON struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	State  string `json:"state"` // ok | quiet | missing | none
	Detail string `json:"detail"`
}

type statusJSON struct {
	Quarter     string              `json:"quarter"`
	ClosedAt    string              `json:"closedAt,omitempty"`
	Total       int                 `json:"total"`
	ByProperty  map[string]int      `json:"byProperty"`
	NeedsReview int                 `json:"needsReview"`
	ByReason    map[string]int      `json:"byReason"`
	Decided     int                 `json:"decided"`
	Approximate int                 `json:"approximate"`
	AIApplied   int                 `json:"aiApplied"`
	Accounts    []accountStatusJSON `json:"accounts"`
}

// quarterParam reads ?quarter=, defaulting to the latest quarter with data.
func quarterParam(r *http.Request, txns []core.Transaction) (core.Quarter, error) {
	if v := r.URL.Query().Get("quarter"); v != "" {
		return core.ParseQuarter(v)
	}
	q, ok := report.LatestQuarter(txns)
	if !ok {
		return core.Quarter{}, errors.New("no transactions imported yet")
	}
	return q, nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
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
	st := report.BuildStatus(s.opt.Config, txns, q, categorize.ApproxPrefix)
	closed, err := s.opt.Store.ClosedQuarters(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := statusJSON{Quarter: q.String(), Total: st.Total, ByProperty: st.ByProperty, NeedsReview: st.NeedsReview,
		ByReason: st.ByReason, Decided: st.Decided, Approximate: st.Approximate, AIApplied: st.AIApplied, Accounts: []accountStatusJSON{}}
	if at, ok := closed[q.String()]; ok {
		out.ClosedAt = at.Format("01/02/2006")
	}
	now := time.Now()
	for _, a := range s.opt.Config.Accounts {
		c := st.AccountCoverage(a.ID, now)
		out.Accounts = append(out.Accounts, accountStatusJSON{ID: a.ID, Label: a.SourceLabel, State: c.State, Detail: c.Detail})
	}
	writeJSON(w, http.StatusOK, out)
}
