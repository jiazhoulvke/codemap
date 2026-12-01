// Package storage owns the SQLite index database, its schema and all I/O.
package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Open opens the index database. Write connections are limited to one to keep
// WAL writes serialized; read-only connections use mode=ro and may be pooled.
func Open(path string, readonly bool) (*sql.DB, error) {
	if !readonly {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("storage: create index dir: %w", err)
			}
		}
	}

	dsn := "file:" + filepath.ToSlash(path)
	if readonly {
		dsn += "?mode=ro"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: open %q: %w", path, err)
	}
	if readonly {
		db.SetMaxOpenConns(4)
		// WAL checkpoint during a concurrent writer must not make read
		// requests fail immediately with SQLITE_BUSY (§6.6).
		if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
			db.Close()
			return nil, fmt.Errorf("storage: busy_timeout: %w", err)
		}
		return db, nil
	}

	db.SetMaxOpenConns(1)
	pragmas := []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA busy_timeout=5000`,
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("storage: %s: %w", p, err)
		}
	}
	return db, nil
}
