package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ipramono/rentbook/internal/categorize"
	"github.com/ipramono/rentbook/internal/denyfiles"
	"github.com/ipramono/rentbook/internal/importer"
)

// Upload limits: bank exports are small; anything bigger is a mistake.
const (
	maxUploadBytes = 20 << 20 // whole request
	maxFiles       = 30
)

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// safeName keeps only the base name and harmless characters, so a crafted
// name can never write outside the imports directory.
func safeName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	base = unsafeName.ReplaceAllString(base, "_")
	base = strings.TrimLeft(base, ".")
	if base == "" || base == "_" {
		base = "upload.csv"
	}
	return base
}

type importFileJSON struct {
	Name         string   `json:"name"`
	AccountID    string   `json:"accountId,omitempty"`
	AccountLabel string   `json:"accountLabel,omitempty"`
	Read         int      `json:"read"`
	New          int      `json:"new"`
	Present      int      `json:"present"`
	Skipped      int      `json:"skipped"` // before the books start
	Warnings     []string `json:"warnings,omitempty"`
	Error        string   `json:"error,omitempty"`
	NeedsAccount bool     `json:"needsAccount,omitempty"` // name matched no account: ask the owner
	SavedAs      string   `json:"savedAs,omitempty"`
}

type importJSON struct {
	Files       []importFileJSON `json:"files"`
	Summary     string           `json:"summary,omitempty"` // categorize summary
	DenyTotal   int              `json:"denyTotal"`
	DenyNew     int              `json:"denyNew"`
	DenyUpdated bool             `json:"denyUpdated"`
}

// handleImport takes multipart "file" parts; an optional "account" field
// applies to all files in the request (used to retry a file whose account
// couldn't be detected).
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("upload too large or malformed (limit %d MB): %w", maxUploadBytes>>20, err))
		return
	}
	parts := r.MultipartForm.File["file"]
	if len(parts) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("no files in the upload"))
		return
	}
	if len(parts) > maxFiles {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("too many files (limit %d)", maxFiles))
		return
	}
	account := r.FormValue("account")
	if account != "" {
		if _, ok := s.opt.Config.Account(account); !ok {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("unknown account %q", account))
			return
		}
	}
	ctx := r.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	out := importJSON{Files: []importFileJSON{}}
	imported := 0
	day := filepath.Join(s.opt.ImportDir, time.Now().Format("2006-01-02"))
	for _, fh := range parts {
		name := safeName(fh.Filename)
		res := importFileJSON{Name: name}
		if !strings.EqualFold(filepath.Ext(name), ".csv") {
			res.Error = "not a .csv file"
			out.Files = append(out.Files, res)
			continue
		}
		f, err := fh.Open()
		if err != nil {
			res.Error = err.Error()
			out.Files = append(out.Files, res)
			continue
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			res.Error = err.Error()
			out.Files = append(out.Files, res)
			continue
		}
		acct := account
		if acct == "" {
			id, err := importer.DetectAccount(s.opt.Config, name)
			if err != nil {
				res.NeedsAccount = true
				res.Error = err.Error()
				out.Files = append(out.Files, res)
				continue
			}
			acct = id
		}
		rep, err := importer.ImportFile(ctx, s.opt.Config, s.opt.Store, acct, name, data, time.Now())
		a, _ := s.opt.Config.Account(acct)
		res.AccountID, res.AccountLabel = acct, a.SourceLabel
		if err != nil {
			res.Error = err.Error()
			out.Files = append(out.Files, res)
			continue
		}
		res.Read, res.New, res.Present, res.Skipped, res.Warnings = rep.Stats.Read+rep.Skipped, rep.Stats.New, rep.Stats.Present, rep.Skipped, rep.Warnings
		if saved, err := keepCopy(day, name, data); err == nil {
			res.SavedAs = saved
		} else {
			res.Warnings = append(res.Warnings, "imported, but could not keep a copy: "+err.Error())
		}
		imported++
		out.Files = append(out.Files, res)
	}
	if imported > 0 {
		s.logEvent(fmt.Sprintf("imported %d new row(s)", imported))
		sum, err := categorize.Run(ctx, s.opt.Config, s.engine(), s.opt.Store)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out.Summary = sum.String()
		if s.opt.DenyDir != "" {
			if info, err := os.Stat(s.opt.DenyDir); err == nil && info.IsDir() {
				added, total, err := denyfiles.RefreshAuto(ctx, s.opt.Config, s.opt.Store, s.opt.DenyDir)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err)
					return
				}
				out.DenyUpdated, out.DenyTotal, out.DenyNew = true, total, len(added)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// keepCopy saves the uploaded file under dir, never overwriting a different
// file: an identical file is reused, otherwise a numbered name is chosen.
func keepCopy(dir, name string, data []byte) (string, error) {
	if dir == "" {
		return "", errors.New("no import directory configured")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		p := filepath.Join(dir, cand)
		existing, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			return p, os.WriteFile(p, data, 0o600)
		}
		if err == nil && bytes.Equal(existing, data) {
			return p, nil
		}
	}
	return "", errors.New("too many files with the same name")
}
