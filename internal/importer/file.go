package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/store"
)

// FileReport is the outcome of importing one file into a store.
type FileReport struct {
	File      string
	AccountID string
	Stats     store.ImportStats
	Skipped   int // rows dated before the books start (config books_start), not imported
	Warnings  []string
}

// ImportFile parses one export and stores it. accountID may be empty, in
// which case it is detected from the file name. The file is imported
// atomically: a parse error stores nothing.
func ImportFile(ctx context.Context, cfg *config.Config, st store.Store, accountID, name string, data []byte, now time.Time) (*FileReport, error) {
	if accountID == "" {
		id, err := DetectAccount(cfg, name)
		if err != nil {
			return nil, err
		}
		accountID = id
	}
	res, err := Parse(cfg, accountID, name, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	skipped := 0
	if start, ok := cfg.Start(); ok {
		kept := res.Transactions[:0]
		for _, t := range res.Transactions {
			if t.Date.Before(start) {
				skipped++
				continue
			}
			kept = append(kept, t)
		}
		res.Transactions = kept
	}
	sum := sha256.Sum256(data)
	stats, err := st.Import(ctx, store.ImportBatch{
		AccountID: accountID, File: res.File, FileSHA256: hex.EncodeToString(sum[:]), ImportedAt: now,
	}, res.Transactions)
	if err != nil {
		return nil, err
	}
	return &FileReport{File: res.File, AccountID: accountID, Stats: stats, Skipped: skipped, Warnings: res.Warnings}, nil
}
