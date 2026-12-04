package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/rules"
	"github.com/ipramono/rentbook/internal/store/memstore"
)

// newEmptyServer has no transactions yet, and temp import/deny-list dirs.
func newEmptyServer(t *testing.T) (*Server, string) {
	t.Helper()
	cfg, err := config.Load("../../examples/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rules.LoadFile("../../examples/rules.yaml", cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	deny := filepath.Join(dir, "private")
	_ = os.MkdirAll(deny, 0o700)
	_ = os.WriteFile(filepath.Join(deny, "denylist.txt"), []byte("Zanzibar Fakename\n"), 0o600)
	s, err := New(Options{Config: cfg, Rules: eng, Store: memstore.New(), DenyDir: deny,
		ImportDir: filepath.Join(deny, "imports"), UI: fstest.MapFS{"index.html": {Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	s.SetPort(port)
	return s, filepath.Join(deny, "imports")
}

type upload struct{ name, body string }

func postImport(t *testing.T, s *Server, account string, files ...upload) (int, importJSON) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, f := range files {
		fw, _ := mw.CreateFormFile("file", f.name)
		_, _ = fw.Write([]byte(f.body))
	}
	if account != "" {
		_ = mw.WriteField("account", account)
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/import", &b)
	r.Host = "localhost:" + strconv.Itoa(port)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set(TokenHeader, s.Token())
	r.Header.Set("Origin", "http://localhost:"+strconv.Itoa(port))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var out importJSON
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../testdata/fixtures/exports", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImportFlow(t *testing.T) {
	s, imports := newEmptyServer(t)
	q1 := fixture(t, "chase0101_2026Q1.csv")

	code, out := postImport(t, s, "", upload{"chase0101_2026Q1.csv", q1})
	if code != 200 || len(out.Files) != 1 || out.Files[0].New == 0 || out.Files[0].AccountID != "sp-checking" || out.Files[0].Error != "" {
		t.Fatalf("first import: %d %+v", code, out)
	}
	if !strings.HasPrefix(out.Files[0].SavedAs, imports) {
		t.Errorf("copy saved outside the imports dir: %s", out.Files[0].SavedAs)
	}
	if out.Summary == "" || !out.DenyUpdated || out.DenyTotal == 0 {
		t.Errorf("categorize/deny-list refresh missing: %+v", out)
	}
	first := out.Files[0].SavedAs

	// Same file again: nothing new, and the kept copy is reused, not duplicated.
	_, out = postImport(t, s, "", upload{"chase0101_2026Q1.csv", q1})
	if out.Files[0].New != 0 || out.Files[0].Present == 0 || out.Files[0].SavedAs != first {
		t.Errorf("re-import: %+v", out.Files[0])
	}
	// Same name, different content: kept under a numbered name.
	_, out = postImport(t, s, "", upload{"chase0101_2026Q1.csv", fixture(t, "chase0101_2026Q2.csv")})
	if out.Files[0].SavedAs == first || !strings.HasSuffix(out.Files[0].SavedAs, "chase0101_2026Q1-1.csv") {
		t.Errorf("different content must not overwrite: %s", out.Files[0].SavedAs)
	}
}

func TestImportUnknownAccountThenRetry(t *testing.T) {
	s, _ := newEmptyServer(t)
	body := fixture(t, "chase0202_2026Q1.csv")
	_, out := postImport(t, s, "", upload{"statement.csv", body})
	if !out.Files[0].NeedsAccount || out.Files[0].New != 0 || out.Summary != "" {
		t.Fatalf("unknown file should ask for the account: %+v", out)
	}
	_, out = postImport(t, s, "sp-card", upload{"statement.csv", body})
	if out.Files[0].NeedsAccount || out.Files[0].New == 0 || out.Files[0].AccountLabel != "Ink 0202" {
		t.Errorf("retry with account: %+v", out.Files[0])
	}
	// Wrong format for the chosen account: rejected with the reason.
	_, out = postImport(t, s, "shared-card", upload{"statement.csv", body})
	if out.Files[0].Error == "" || !strings.Contains(out.Files[0].Error, "does not look like") {
		t.Errorf("format mismatch should be explained: %+v", out.Files[0])
	}
	if code, _ := postImport(t, s, "nope", upload{"statement.csv", body}); code != 400 {
		t.Errorf("unknown account: %d", code)
	}
}

func TestImportRejectsBadInput(t *testing.T) {
	s, imports := newEmptyServer(t)
	_, out := postImport(t, s, "", upload{"notes.txt", "hello"})
	if out.Files[0].Error != "not a .csv file" {
		t.Errorf("non-csv: %+v", out.Files[0])
	}
	// A crafted name can't escape the imports directory.
	_, out = postImport(t, s, "sp-checking", upload{"../../../evil.csv", fixture(t, "chase0101_2026Q1.csv")})
	if out.Files[0].Name != "evil.csv" || !strings.HasPrefix(out.Files[0].SavedAs, imports+string(filepath.Separator)) {
		t.Errorf("path traversal: %+v", out.Files[0])
	}
	if code, _ := postImport(t, s, ""); code != 400 {
		t.Errorf("empty upload: %d", code)
	}
	big := strings.Repeat("x", maxUploadBytes+1)
	if code, _ := postImport(t, s, "", upload{"big.csv", big}); code != 400 {
		t.Errorf("oversized upload: %d", code)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"chase-1234-q3.csv":    "chase-1234-q3.csv",
		"../../etc/passwd.csv": "passwd.csv",
		`C:\Users\x\amex.csv`:  "amex.csv",
		"..hidden.csv":         "hidden.csv",
		"my statement (1).csv": "my_statement_1_.csv",
		"":                     "upload.csv",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}
