package storage

import (
	"path/filepath"
	"testing"
)

func TestMigrateIdempotentAndVersionGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("second migration must be idempotent: %v", err)
	}

	var version string
	if err := db.QueryRow(`SELECT value FROM metadata WHERE key='schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "1" {
		t.Fatalf("schema_version = %q, want 1", version)
	}

	// FTS integrity check with the correct rank-column syntax.
	if _, err := db.Exec(`INSERT INTO symbols_fts(symbols_fts,rank) VALUES('integrity-check',1)`); err != nil {
		t.Fatalf("FTS integrity-check failed: %v", err)
	}

	if _, err := db.Exec(`UPDATE metadata SET value='99' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err == nil {
		t.Fatal("opening a newer-schema database must fail")
	}
}
