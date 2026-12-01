package lsp

import (
	"database/sql"
	"fmt"
	"strconv"

	"github.com/jiazhoulvke/codemap/internal/storage"
)

// OpenIndex opens the pre-built index read-only and validates its metadata.
// An empty or missing index is an error: codemap-lsp never builds an index on
// its own (a cold full index can take minutes).
func OpenIndex(cfg *Config) (*sql.DB, error) {
	if cfg.IndexPath == "" {
		return nil, fmt.Errorf("lsp: no index path configured")
	}
	db, err := storage.Open(cfg.IndexPath, true)
	if err != nil {
		return nil, fmt.Errorf("lsp: index not available at %s; run codemap index first: %w", cfg.IndexPath, err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM packages`).Scan(&count); err != nil {
		db.Close()
		return nil, fmt.Errorf("lsp: index at %s is invalid (run codemap index first): %w", cfg.IndexPath, err)
	}
	if count == 0 {
		db.Close()
		return nil, fmt.Errorf("lsp: index at %s is empty (run codemap index first)", cfg.IndexPath)
	}
	return db, nil
}

// IndexInfo is the diagnostic summary exposed by the status handler/log.
type IndexInfo struct {
	SchemaVersion string
	StartedAt     int64
	Packages      int
	Symbols       int
	Refs          int
}

// ReadIndexInfo reads metadata and row counts from the index.
func ReadIndexInfo(db *sql.DB) (IndexInfo, error) {
	var info IndexInfo
	if err := db.QueryRow(`SELECT value FROM metadata WHERE key='schema_version'`).Scan(&info.SchemaVersion); err != nil && err != sql.ErrNoRows {
		return info, err
	}
	var raw string
	if err := db.QueryRow(`SELECT value FROM metadata WHERE key='index_started_at'`).Scan(&raw); err == nil {
		info.StartedAt, _ = strconv.ParseInt(raw, 10, 64)
	}
	for _, q := range []struct {
		query string
		dest  *int
	}{
		{`SELECT count(*) FROM packages`, &info.Packages},
		{`SELECT count(*) FROM symbols`, &info.Symbols},
		{`SELECT count(*) FROM refs`, &info.Refs},
	} {
		if err := db.QueryRow(q.query).Scan(q.dest); err != nil {
			return info, err
		}
	}
	return info, nil
}
