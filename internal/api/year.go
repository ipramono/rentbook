package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/core"
	"github.com/ipramono/rentbook/internal/report"
	"github.com/ipramono/rentbook/internal/store"
)

type moneyJSON struct {
	Cents int64  `json:"cents"`
	Text  string `json:"text"` // sheet format, e.g. -$1,234.56
}

func money(m core.Money) moneyJSON { return moneyJSON{Cents: int64(m), Text: m.SheetString()} }

type yearRowJSON struct {
	Category string       `json:"category"`
	Quarters [4]moneyJSON `json:"quarters"`
	Total    moneyJSON    `json:"total"`
}

type yearPropertyJSON struct {
	Code       string        `json:"code"`
	Name       string        `json:"name"`
	Partial    bool          `json:"partial"`
	ScopeLabel string        `json:"scopeLabel,omitempty"`
	Rows       []yearRowJSON `json:"rows"` // categories with any activity, sheet order
	Net        yearRowJSON   `json:"net"`
}

type yearQuarterJSON struct {
	Quarter         string   `json:"quarter"`
	State           string   `json:"state"` // empty | complete | incomplete | in_progress | closed
	Transactions    int      `json:"transactions"`
	NeedsReview     int      `json:"needsReview"`
	ClosedAt        string   `json:"closedAt,omitempty"`
	MissingAccounts []string `json:"missingAccounts,omitempty"` // part of the quarter has no imported data
	QuietAccounts   []string `json:"quietAccounts,omitempty"`   // covered, but the last row is well before quarter end
}

type yearJSON struct {
	Year       int                `json:"year"`
	Years      []int              `json:"years"`
	Quarters   [4]yearQuarterJSON `json:"quarters"`
	Properties []yearPropertyJSON `json:"properties"`
}

func (s *Server) handleYear(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	txns, err := s.opt.Store.Transactions(ctx, store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	years := map[int]bool{}
	latest := 0
	for _, t := range txns {
		if q, err := core.QuarterOf(t.Period); err == nil {
			years[q.Year] = true
			latest = max(latest, q.Year)
		}
	}
	year := latest
	if v := r.URL.Query().Get("year"); v != "" {
		if year, err = strconv.Atoi(v); err != nil || year < 2000 || year > 2100 {
			writeErr(w, http.StatusBadRequest, errNotAYear(v))
			return
		}
	}
	closed, err := s.opt.Store.ClosedQuarters(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := yearJSON{Year: year, Years: []int{}, Properties: []yearPropertyJSON{}}
	for y := latest; y >= 2000 && len(out.Years) < len(years); y-- {
		if years[y] {
			out.Years = append(out.Years, y)
		}
	}
	now := time.Now()
	for i := range out.Quarters {
		q := core.Quarter{Year: year, Q: i + 1}
		st := report.BuildStatus(s.opt.Config, txns, q, categorize.ApproxPrefix)
		yq := yearQuarterJSON{Quarter: q.String(), Transactions: st.Total, NeedsReview: st.NeedsReview}
		for _, a := range s.opt.Config.Accounts {
			switch st.AccountCoverage(a.ID, now).State {
			case report.CoverageMissing, report.CoverageNone:
				yq.MissingAccounts = append(yq.MissingAccounts, a.SourceLabel)
			case report.CoverageQuiet:
				yq.QuietAccounts = append(yq.QuietAccounts, a.SourceLabel)
			}
		}
		start := st.QuarterEnd.AddDate(0, -3, 1)
		switch {
		case st.Total == 0:
			yq.State = "empty"
		case !closed[q.String()].IsZero():
			yq.State, yq.ClosedAt = "closed", closed[q.String()].Format("01/02/2006")
		case now.Before(st.QuarterEnd.AddDate(0, 0, 1)) && !now.Before(start):
			yq.State = "in_progress"
		case len(yq.MissingAccounts) > 0 || st.NeedsReview > 0:
			yq.State = "incomplete"
		default:
			yq.State = "complete"
		}
		out.Quarters[i] = yq
	}
	a := report.BuildAnnual(s.opt.Config, txns, year)
	for _, p := range s.opt.Config.Properties {
		yp := yearPropertyJSON{Code: p.Code, Name: p.Name, Partial: p.Scope == "partial", ScopeLabel: p.ScopeLabel, Rows: []yearRowJSON{}}
		qs := a.Totals[p.Code]
		var net [4]core.Money
		for _, c := range core.PnLCategories {
			row := yearRowJSON{Category: string(c)}
			var total core.Money
			any := false
			for i := range qs {
				v := qs[i][c]
				net[i] += v
				total += v
				row.Quarters[i] = money(v)
				any = any || v != 0
			}
			row.Total = money(total)
			if any {
				yp.Rows = append(yp.Rows, row)
			}
		}
		yp.Net = yearRowJSON{Category: "Net"}
		var total core.Money
		for i := range net {
			total += net[i]
			yp.Net.Quarters[i] = money(net[i])
		}
		yp.Net.Total = money(total)
		out.Properties = append(out.Properties, yp)
	}
	writeJSON(w, http.StatusOK, out)
}

type errNotAYear string

func (e errNotAYear) Error() string { return "invalid year " + strconv.Quote(string(e)) }
