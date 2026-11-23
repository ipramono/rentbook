// Package api serves rentbook's local UI and its JSON API (SPEC.md §17). Like
// internal/cli it is a thin layer over the core packages. It is built for one
// user on one machine: it binds to loopback only and refuses cross-site use.
package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ipramono/rentbook/internal/ai"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store"
)

// TokenCookie and TokenHeader carry the per-launch token (SPEC.md §17.3).
const (
	TokenCookie = "rentbook_token"
	TokenHeader = "X-Rentbook-Token"
)

// Options configures a server.
type Options struct {
	Config    *config.Config
	Rules     *rules.Engine
	RulesPath string
	Store     store.Store
	DenyDir   string            // directory with the deny-list files
	ImportDir string            // where uploaded exports are copied
	UI        fs.FS             // static UI files
	Advisor   func() ai.Advisor // Claude client for "Ask Claude"; nil disables sending
	NotesPath string            // owner's house notes (private/bookkeeping-notes.md), optional
}

// Server is the local HTTP server.
type Server struct {
	opt     Options
	token   string
	started time.Time
	port    int

	mu      sync.Mutex // guards rules
	rules   *rules.Engine
	writeMu sync.Mutex // serializes data changes (imports, decisions, rules)
	sess    *session   // what happened since start, for the session summary
}

// New creates a server with a fresh random token.
func New(opt Options) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	s := &Server{opt: opt, token: hex.EncodeToString(b), started: time.Now(), rules: opt.Rules}
	s.startSession()
	return s, nil
}

// Listen binds to 127.0.0.1 only. Port 0 picks a free port.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// Serve serves on l until it is closed. l must be a loopback listener.
func (s *Server) Serve(l net.Listener) error {
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		return fmt.Errorf("api: refusing to serve on non-loopback address %v", l.Addr())
	}
	s.port = addr.Port
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	err := srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Port is the port being served (after Serve has started).
func (s *Server) Port() int { return s.port }

// SetPort lets tests use Handler without a listener.
func (s *Server) SetPort(p int) { s.port = p }

// Token returns the per-launch token (tests only need it; the UI gets it as a cookie).
func (s *Server) Token() string { return s.token }

func (s *Server) engine() *rules.Engine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rules
}

func (s *Server) setEngine(e *rules.Engine) {
	s.mu.Lock()
	s.rules = e
	s.mu.Unlock()
}

// Handler returns the full handler with the security layer.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	ui := http.FileServer(http.FS(s.opt.UI))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Unknown API paths never fall through to the UI, which only answers GET.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErr(w, http.StatusNotFound, errors.New("no such API endpoint"))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Hand the page its token as a same-site cookie it can read and echo.
		http.SetCookie(w, &http.Cookie{Name: TokenCookie, Value: s.token, Path: "/", SameSite: http.SameSiteStrictMode})
		ui.ServeHTTP(w, r)
	}))
	return s.secure(mux)
}

func (s *Server) allowedHost(h string) bool {
	p := strconv.Itoa(s.port)
	return h == "localhost:"+p || h == "127.0.0.1:"+p
}

func (s *Server) allowedOrigin(o string) bool {
	p := strconv.Itoa(s.port)
	return o == "http://localhost:"+p || o == "http://127.0.0.1:"+p
}

// secure enforces SPEC.md §17.3 on every request.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")

		// DNS rebinding: only our own host names.
		if !s.allowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			got := r.Header.Get(TokenHeader)
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
				writeErr(w, http.StatusForbidden, errors.New("missing or wrong token"))
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.allowedOrigin(r.Header.Get("Origin")) {
				writeErr(w, http.StatusForbidden, errors.New("cross-origin request refused"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
