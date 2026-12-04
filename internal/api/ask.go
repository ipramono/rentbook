package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/denyfiles"
	"github.com/ipramono/rentbook/internal/store"
)

type askReq struct {
	Key      string    `json:"key"`
	Question string    `json:"question"`
	History  []ai.Turn `json:"history"`
}

type askPreviewJSON struct {
	Payload   string `json:"payload"`            // exactly what would be sent
	CopyText  string `json:"copyText,omitempty"` // for "Copy for Claude"; empty when blocked
	Blocked   bool   `json:"blocked"`
	BlockedAt string `json:"blockedAt,omitempty"` // deny-list file:line, never the term
	AIEnabled bool   `json:"aiEnabled"`
	Model     string `json:"model"`
}

type askReplyJSON struct {
	ai.AskReply
	Model string `json:"model"`
}

const maxQuestion = 2000

// buildAsk validates the request and returns the redacted payload plus the
// deny-list verdict. Both endpoints share it, so preview == what is sent.
func (s *Server) buildAsk(r *http.Request) (ai.AskRequest, string, string, error) {
	var req askReq
	if err := decode(r, &req); err != nil {
		return ai.AskRequest{}, "", "", err
	}
	q := strings.TrimSpace(req.Question)
	if q == "" {
		return ai.AskRequest{}, "", "", errors.New("type a question first")
	}
	if len(q) > maxQuestion || len(req.History) > 20 {
		return ai.AskRequest{}, "", "", errors.New("question or conversation too long")
	}
	for _, t := range req.History {
		if (t.Role != "owner" && t.Role != "claude") || len(t.Text) > 4*maxQuestion {
			return ai.AskRequest{}, "", "", errors.New("malformed conversation")
		}
	}
	t, all, err := s.find(r, req.Key)
	if err != nil {
		return ai.AskRequest{}, "", "", err
	}
	deny, err := denyfiles.Load(s.opt.DenyDir)
	if err != nil {
		ar := ai.BuildAsk(s.opt.Config, t, all, s.notes(), req.History, q, nil)
		payload, _ := ai.MarshalAsk(ar)
		return ar, payload, "no deny-list", fmt.Errorf("%w", err)
	}
	ar := ai.BuildAsk(s.opt.Config, t, all, s.notes(), req.History, q, deny.Mask)
	payload, err := ai.MarshalAsk(ar)
	if err != nil {
		return ai.AskRequest{}, "", "", err
	}
	if file, line, hit := deny.HitWhere(payload); hit {
		return ar, payload, fmt.Sprintf("%s:%d", file, line), nil
	}
	return ar, payload, "", nil
}

func (s *Server) handleAskPreview(w http.ResponseWriter, r *http.Request) {
	_, payload, blockedAt, err := s.buildAsk(r)
	if err != nil && payload == "" {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p := askPreviewJSON{Payload: payload, Blocked: blockedAt != "", BlockedAt: blockedAt,
		AIEnabled: s.opt.Config.AI.Enabled, Model: s.opt.Config.AI.ModelOrDefault()}
	if !p.Blocked {
		p.CopyText = ai.CopyText(payload)
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	if !s.opt.Config.AI.Enabled {
		writeErr(w, http.StatusBadRequest, errors.New("the AI step is off: set `ai: { enabled: true }` in private/config.yaml and restart rentbook serve"))
		return
	}
	if s.opt.Advisor == nil {
		writeErr(w, http.StatusInternalServerError, errors.New("no AI client configured"))
		return
	}
	ar, _, blockedAt, err := s.buildAsk(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if blockedAt != "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("not sent: the question or card still contains the deny-list entry at %s; rephrase without it", blockedAt))
		return
	}
	adv := s.opt.Advisor()
	reply, err := adv.Ask(r.Context(), ar)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if !contains(pickable(), reply.Category) {
		reply.Category = ""
	}
	if !s.isProperty(reply.Property) {
		reply.Property = ""
	}
	writeJSON(w, http.StatusOK, askReplyJSON{AskReply: reply, Model: adv.Model()})
}

// notes reads the owner's house notes; missing is fine.
func (s *Server) notes() string {
	if s.opt.NotesPath == "" {
		return ""
	}
	b, err := os.ReadFile(s.opt.NotesPath)
	if err != nil {
		return ""
	}
	return string(b)
}

type contextBlockedJSON struct {
	Error string   `json:"error"`
	Hits  []string `json:"hits"` // deny-list file:line, never the terms
}

// handleContext returns the redacted context pack for a Claude Project, or a
// list of deny-list hits (file:line) if anything private would slip through.
func (s *Server) handleContext(w http.ResponseWriter, r *http.Request) {
	txns, err := s.opt.Store.Transactions(r.Context(), store.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	deny, err := denyfiles.Load(s.opt.DenyDir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pack := ai.BuildContext(s.opt.Config, txns, s.notes(), time.Now(), deny.Mask)
	if hits := deny.AllHits(pack); len(hits) > 0 {
		writeJSON(w, http.StatusConflict, contextBlockedJSON{
			Error: "not produced: your notes file (bookkeeping-notes.md) contains deny-listed text; remove it and try again",
			Hits:  hits,
		})
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rentbook-context-`+time.Now().Format("2006-01-02")+`.md"`)
	_, _ = w.Write([]byte(pack))
}
