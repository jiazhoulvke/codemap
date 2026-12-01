package storage

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiazhoulvke/codemap/internal/core"
)

func testPackage() core.PackageIndex {
	return core.PackageIndex{
		PkgPath: "example.com/p",
		Symbols: []core.Symbol{
			{
				ID: "go:example.com/p#getUserName", Name: "getUserName",
				Qualified: "example.com/p.getUserName", Kind: "function",
				Language: "go", File: "p.go", Line: 1, Col: 1, EndLine: 1,
			},
		},
		References: []core.Reference{
			{FromSymbolID: "go:example.com/p#Call", ToSymbolID: "go:example.com/p#getUserName", File: "p.go", Line: 5, Col: 2, Kind: "call", Role: "read"},
		},
		MethodSets: []core.MethodSet{
			{TypeSymbolID: "go:example.com/p#T", IsInterface: true, Methods: []core.Method{{Name: "M", Fingerprint: "()()", Sum: 1}}},
		},
		Summary: core.PackageSummary{PkgPath: "example.com/p", ExportHash: "abc", Imports: []string{"fmt"}},
	}
}

func TestWritePackagesAndFTS(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "i.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}

	pkg := testPackage()
	if err := WritePackages(db, []core.PackageIndex{pkg}, "", time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := db.QueryRow(`SELECT count(*) FROM symbols_fts WHERE symbols_fts MATCH ?`, `"user"`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("trigram match count = %d, want 1", n)
	}
	var norm string
	if err := db.QueryRow(`SELECT normalized FROM symbols LIMIT 1`).Scan(&norm); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(norm, "user") || !strings.Contains(norm, "name") {
		t.Fatalf("normalized = %q, want camelCase split", norm)
	}
}

func TestWritePackagesIdempotent(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "i.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	pkg := testPackage()
	if err := WritePackages(db, []core.PackageIndex{pkg}, "", 1); err != nil {
		t.Fatal(err)
	}
	if err := WritePackages(db, []core.PackageIndex{pkg}, "", 2); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM symbols`, 1},
		{`SELECT count(*) FROM refs`, 1},
		{`SELECT count(*) FROM method_sets`, 1},
	} {
		var got int
		if err := db.QueryRow(q.query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != q.want {
			t.Fatalf("%s = %d, want %d", q.query, got, q.want)
		}
	}
}

func TestNormalizeForFTS(t *testing.T) {
	tests := map[string]string{
		"getUserName": "get user name",
		"HTTPServer":  "http server",
		"snake_case":  "snake case",
	}
	for in, want := range tests {
		if got := normalizeForFTS(in); got != want {
			t.Fatalf("normalizeForFTS(%q) = %q, want %q", in, got, want)
		}
	}
}
