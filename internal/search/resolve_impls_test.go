package search

import (
	"errors"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func TestResolveSymbol(t *testing.T) {
	db := testDB(t)
	insertSymbols(t, db, sampleSymbols())

	id, err := ResolveSymbol(db, "getUserName", "", "")
	if err != nil || id != "go:example.com/p#getUserName" {
		t.Fatalf("ResolveSymbol = %q, %v", id, err)
	}
	id, err = ResolveSymbol(db, "whatever", "go:example.com/p#getUserName", "")
	if err != nil || id != "go:example.com/p#getUserName" {
		t.Fatalf("--id override = %q, %v", id, err)
	}
	_, err = ResolveSymbol(db, "e", "", "")
	var amb *AmbiguityError
	if !errors.As(err, &amb) || len(amb.Candidates) < 2 {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	_, err = ResolveSymbol(db, "doesnotexist", "", "")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestFindImplementations(t *testing.T) {
	db := testDB(t)
	iface := core.PackageIndex{
		PkgPath: "example.com/p",
		MethodSets: []core.MethodSet{
			{TypeSymbolID: "go:example.com/p#Greeter", IsInterface: true,
				Methods: []core.Method{{Name: "Greet", Fingerprint: "()()", Sum: 42}}},
			{TypeSymbolID: "go:example.com/p#Impl", IsInterface: false,
				Methods: []core.Method{{Name: "Greet", Fingerprint: "()()", Sum: 42}, {Name: "Extra", Fingerprint: "()()", Sum: 7}}},
			{TypeSymbolID: "go:example.com/p#Wrong", IsInterface: false,
				Methods: []core.Method{{Name: "Greet", Fingerprint: "(int)()", Sum: 99}}},
		},
	}
	if err := storage.WritePackages(db, []core.PackageIndex{iface}, "", 1); err != nil {
		t.Fatal(err)
	}
	got, err := FindImplementations(db, "go:example.com/p#Greeter")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "go:example.com/p#Impl" {
		t.Fatalf("implementations = %v", got)
	}
}
