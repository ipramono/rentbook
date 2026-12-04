package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/importer"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

const port = 8787

// newTestServer loads the fixture world (fake data only) into memory.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rules.LoadFile("../../examples/rules.yaml", cfg)
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	files, _ := filepath.Glob("../../testdata/fixtures/exports/*.csv")
	for _, f := range files {
		data, _ := os.ReadFile(f)
		if _, err := importer.ImportFile(ctx, cfg, st, "", f, data, time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := categorize.Run(ctx, cfg, eng, st); err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>t</title>")}}
	s, err := New(Options{Config: cfg, Rules: eng, Store: st, UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	s.SetPort(port)
	return s
}

type req struct {
	method, path, host, origin, token string
	body                              string
}

func do(t *testing.T, s *Server, r req) *httptest.ResponseRecorder {
	t.Helper()
	if r.method == "" {
		r.method = http.MethodGet
	}
	if r.host == "" {
		r.host = "localhost:" + strconv.Itoa(port)
	}
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	hr.Host = r.host
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	if r.token != "" {
		hr.Header.Set(TokenHeader, r.token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, hr)
	return w
}

func TestUIIsServedWithTokenCookieAndHeaders(t *testing.T) {
	s := newTestServer(t)
	w := do(t, s, req{path: "/"})
	if w.Code != 200 {
		t.Fatalf("GET / = %d", w.Code)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == TokenCookie {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value != s.Token() || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("token cookie = %+v", cookie)
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Error("scripts must not allow unsafe-inline")
	}
	if w.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("missing X-Frame-Options")
	}
}

func TestSecurity(t *testing.T) {
	s := newTestServer(t)
	good := "http://localhost:" + strconv.Itoa(port)
	tests := []struct {
		name string
		r    req
		want int
	}{
		{"foreign host (DNS rebinding) on the UI", req{path: "/", host: "evil.example:" + strconv.Itoa(port)}, 403},
		{"foreign host on the API, even with the token", req{path: "/api/meta", host: "evil.example", token: s.Token()}, 403},
		{"right host, wrong port", req{path: "/", host: "localhost:9999"}, 403},
		{"API without token", req{path: "/api/meta"}, 403},
		{"API with wrong token", req{path: "/api/meta", token: "nope"}, 403},
		{"API with token", req{path: "/api/meta", token: s.Token()}, 200},
		{"127.0.0.1 host is fine", req{path: "/api/meta", host: "127.0.0.1:" + strconv.Itoa(port), token: s.Token()}, 200},
		{"state change from another origin", req{method: "POST", path: "/api/meta", token: s.Token(), origin: "https://evil.example"}, 403},
		{"state change without Origin", req{method: "POST", path: "/api/meta", token: s.Token()}, 403},
		{"state change, same origin, passes the guard", req{method: "POST", path: "/api/nope", token: s.Token(), origin: good}, 404},
		{"UI only answers GET", req{method: "POST", path: "/"}, 405},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := do(t, s, tt.r)
			if w.Code != tt.want {
				t.Errorf("status %d, want %d (%s)", w.Code, tt.want, w.Body.String())
			}
			if v := w.Header().Get("Access-Control-Allow-Origin"); v != "" {
				t.Errorf("must never send CORS allow headers, got %q", v)
			}
		})
	}
}

func TestPreflightIsNeverGranted(t *testing.T) {
	s := newTestServer(t)
	hr := httptest.NewRequest(http.MethodOptions, "/api/meta", nil)
	hr.Host = "localhost:" + strconv.Itoa(port)
	hr.Header.Set("Origin", "https://evil.example")
	hr.Header.Set("Access-Control-Request-Headers", TokenHeader)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, hr)
	if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Headers") != "" {
		t.Error("preflight must not be granted")
	}
}

func TestListenIsLoopbackOnly(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if ip := l.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Errorf("Listen bound to %v", ip)
	}
	any, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skip("cannot open a non-loopback listener here")
	}
	defer func() { _ = any.Close() }()
	s := newTestServer(t)
	if err := s.Serve(any); err == nil || !strings.Contains(err.Error(), "non-loopback") {
		t.Errorf("Serve on 0.0.0.0 should be refused, got %v", err)
	}
}

func TestMetaAndStatus(t *testing.T) {
	s := newTestServer(t)
	var m metaJSON
	w := do(t, s, req{path: "/api/meta", token: s.Token()})
	if err := json.NewDecoder(w.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if len(m.Properties) != 3 || m.Latest != "2026Q3" || len(m.Quarters) != 3 || m.Quarters[2] != "2026Q1" || m.AIEnabled {
		t.Errorf("meta = %+v", m)
	}
	var st statusJSON
	w = do(t, s, req{path: "/api/status?quarter=2026Q1", token: s.Token()})
	if err := json.NewDecoder(w.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.Quarter != "2026Q1" || st.NeedsReview != 2 || st.ByReason["rule_conflict"] != 1 || st.ByProperty["FK"] != 4 || len(st.Accounts) != 5 {
		t.Errorf("status = %+v", st)
	}
	if w := do(t, s, req{path: "/api/status?quarter=bad", token: s.Token()}); w.Code != 400 || !bytes.Contains(w.Body.Bytes(), []byte(`"error"`)) {
		t.Errorf("bad quarter: %d %s", w.Code, w.Body.String())
	}
}

func TestYear(t *testing.T) {
	s := newTestServer(t)
	var y yearJSON
	w := do(t, s, req{path: "/api/year?year=2026", token: s.Token()})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if err := json.NewDecoder(w.Body).Decode(&y); err != nil {
		t.Fatal(err)
	}
	if y.Year != 2026 || len(y.Properties) != 3 || len(y.Years) != 1 {
		t.Fatalf("year = %+v", y)
	}
	// Q1 has rows needing review in the fixtures; Q4 has no data.
	if y.Quarters[0].State != "incomplete" || y.Quarters[0].NeedsReview != 2 || y.Quarters[3].State != "empty" {
		t.Errorf("quarters = %+v", y.Quarters)
	}
	// FK has no Q2 activity; categories with no activity are left out; net sums rows.
	for _, p := range y.Properties {
		var sum int64
		for _, r := range p.Rows {
			if r.Total.Cents == 0 && r.Quarters == [4]moneyJSON{money(0), money(0), money(0), money(0)} {
				t.Errorf("%s %s: empty category should be omitted", p.Code, r.Category)
			}
			sum += r.Total.Cents
		}
		if sum != p.Net.Total.Cents {
			t.Errorf("%s: net %d != sum of rows %d", p.Code, p.Net.Total.Cents, sum)
		}
		if p.Code == "FK" && (!p.Partial || p.Net.Quarters[1].Cents != 0) {
			t.Errorf("FK: %+v", p)
		}
	}
	if w := do(t, s, req{path: "/api/year?year=abc", token: s.Token()}); w.Code != 400 {
		t.Errorf("bad year: %d", w.Code)
	}
}
