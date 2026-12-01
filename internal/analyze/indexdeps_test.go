package analyze_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func TestIndexDepsMakesExternalInterfaceQueryable(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{
		Root:      fixtureRoot(t),
		IndexPath: dbPath,
		IndexDeps: true, DepDepth: config.DefaultDepDepth,
	}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// io.Writer is an external interface that should now have a method set.
	var count int
	if err := db.QueryRow(
		`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`,
		"go:io#Writer",
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("external io.Writer method set count = %d, want 1", count)
	}

	var raw string
	if err := db.QueryRow(
		`SELECT methods FROM method_sets WHERE type_symbol_id=?`,
		"go:io#Writer",
	).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "" || raw == "[]" {
		t.Fatalf("io.Writer methods empty: %s", raw)
	}
}
