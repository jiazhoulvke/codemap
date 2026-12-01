package storage

import (
	"path/filepath"
	"testing"
)

func TestMetadataRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "index.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}

	if err := SetMeta(db, "build_tags", "linux"); err != nil {
		t.Fatal(err)
	}
	got, err := GetMeta(db, "build_tags")
	if err != nil || got != "linux" {
		t.Fatalf("GetMeta = %q, %v", got, err)
	}
	if got, err := GetMeta(db, "missing"); err != nil || got != "" {
		t.Fatalf("missing key = %q, %v", got, err)
	}
	all, err := AllMeta(db)
	if err != nil || all["build_tags"] != "linux" {
		t.Fatalf("AllMeta = %v, %v", all, err)
	}
}

func TestRegexpRegistered(t *testing.T) {
	db, err := Open(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM (SELECT 'abc' AS s) WHERE s REGEXP '^a'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("regexp match count = %d, want 1", n)
	}
}
