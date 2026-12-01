package analyze_test

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "testdata", "fixture"))
}

func TestFullIndexFixture(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{
		Root:      fixtureRoot(t),
		IndexPath: dbPath,
	}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var symbols, refs, methodSets, packages int
	for _, q := range []struct {
		query string
		dest  *int
	}{
		{`SELECT count(*) FROM symbols`, &symbols},
		{`SELECT count(*) FROM refs`, &refs},
		{`SELECT count(*) FROM method_sets`, &methodSets},
		{`SELECT count(*) FROM packages`, &packages},
	} {
		if err := db.QueryRow(q.query).Scan(q.dest); err != nil {
			t.Fatal(err)
		}
	}
	if packages != 31 {
		t.Fatalf("packages = %d, want 31", packages)
	}
	if symbols < 100 {
		t.Fatalf("symbols = %d, want at least 100", symbols)
	}
	if refs == 0 || methodSets == 0 {
		t.Fatalf("refs=%d methodSets=%d, want > 0", refs, methodSets)
	}

	for _, id := range []string{
		"go:example.com/fixture/p00#helper",
		"go:example.com/fixture/p00#Impl.Greet",
		"go:example.com/fixture/p10#Box.Get",
	} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM symbols WHERE symbol_id=?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("symbol %q count = %d, want 1", id, n)
		}
	}

	var testSymbols int
	if err := db.QueryRow(`SELECT count(*) FROM symbols WHERE file LIKE '%_test.go%'`).Scan(&testSymbols); err != nil {
		t.Fatal(err)
	}
	if testSymbols != 0 {
		t.Fatalf("test-file symbols = %d, want 0", testSymbols)
	}
}
