package storage

import (
	"path/filepath"
	"testing"
)

func TestOpenPragmasAndReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var journal, sync string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journal)
	}
	if err := db.QueryRow(`PRAGMA synchronous`).Scan(&sync); err != nil {
		t.Fatal(err)
	}
	if sync != "1" && sync != "NORMAL" {
		t.Fatalf("synchronous = %q, want 1/NORMAL", sync)
	}

	ro, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.Exec(`CREATE TABLE should_fail(x INTEGER)`); err == nil {
		t.Fatal("readonly connection must reject writes")
	}
}
