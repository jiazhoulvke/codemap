package search

import (
	"database/sql"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := storage.Open(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func insertSymbols(t *testing.T, db *sql.DB, symbols []core.Symbol) {
	t.Helper()
	pkg := core.PackageIndex{
		PkgPath: "example.com/p",
		Symbols: symbols,
	}
	if err := storage.WritePackages(db, []core.PackageIndex{pkg}, "", 1); err != nil {
		t.Fatal(err)
	}
}

func sampleSymbols() []core.Symbol {
	return []core.Symbol{
		{ID: "go:example.com/p#getUserName", Name: "getUserName", Qualified: "p.getUserName", Kind: "function", Language: "go", File: "p.go", Line: 1},
		{ID: "go:example.com/p#HTTPResponse", Name: "HTTPResponse", Qualified: "p.HTTPResponse", Kind: "type", Language: "go", File: "p.go", Line: 2},
		{ID: "go:example.com/p#userhelper", Name: "userhelper", Qualified: "p.userhelper", Kind: "function", Language: "go", File: "p.go", Line: 3},
		{ID: "go:example.com/p#io", Name: "io", Qualified: "p.io", Kind: "variable", Language: "go", File: "p.go", Line: 4},
	}
}
