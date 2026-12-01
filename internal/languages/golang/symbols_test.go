package golang

import (
	"path/filepath"
	"testing"
)

func TestExtractSymbolsPackageLevelAndMembers(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p00")
	root := fixtureRoot(t)
	symbols, objectIDs := extractSymbols(pkg, root)

	want := map[string]string{
		"go:example.com/fixture/p00#Greeter":    "interface",
		"go:example.com/fixture/p00#Impl":       "struct",
		"go:example.com/fixture/p00#New":        "function",
		"go:example.com/fixture/p00#helper":     "function",
		"go:example.com/fixture/p00#Impl.Greet": "method",
		"go:example.com/fixture/p00#Impl.Name":  "field",
	}
	got := make(map[string]string)
	for _, s := range symbols {
		got[s.ID] = s.Kind
	}
	for id, kind := range want {
		if got[id] != kind {
			t.Fatalf("symbol %q kind = %q, want %q (all: %v)", id, got[id], kind, got)
		}
	}
	if len(objectIDs) == 0 {
		t.Fatal("objectIDs map is empty")
	}
	for _, s := range symbols {
		if s.Name == "init" || s.Name == "_" {
			t.Fatalf("forbidden symbol %q emitted", s.Name)
		}
	}
}

func TestExtractSymbolsGenericOrigin(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p10")
	symbols, _ := extractSymbols(pkg, fixtureRoot(t))

	count := map[string]int{}
	for _, s := range symbols {
		count[s.Name]++
	}
	if count["Identity"] != 1 {
		t.Fatalf("Identity symbols = %d, want 1", count["Identity"])
	}
	foundGet := false
	for _, s := range symbols {
		if s.ID == "go:example.com/fixture/p10#Box.Get" {
			foundGet = true
		}
	}
	if !foundGet {
		t.Fatalf("generic method Box.Get missing: %v", symbols)
	}
}

func TestExtractSymbolsUnexportedTypeAndMethod(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p12")
	symbols, _ := extractSymbols(pkg, fixtureRoot(t))
	want := []string{
		"go:example.com/fixture/p12#hidden",
		"go:example.com/fixture/p12#hidden.secret",
		"go:example.com/fixture/p12#doSecret",
	}
	found := map[string]bool{}
	for _, s := range symbols {
		found[s.ID] = true
	}
	for _, id := range want {
		if !found[id] {
			t.Fatalf("missing %q in %v", id, found)
		}
	}
}

func TestExtractSymbolsIllTypedPackageStillYieldsSymbols(t *testing.T) {
	pkg := loadFixturePkg(t, "file="+filepath.Join(fixtureRoot(t), "_broken", "broken.go"))
	if !pkg.IllTyped && len(pkg.Errors) == 0 {
		t.Fatal("expected the broken package to be ill-typed")
	}
	symbols, _ := extractSymbols(pkg, fixtureRoot(t))
	found := false
	for _, s := range symbols {
		if s.Name == "Broken" && s.Kind == "function" {
			found = true
		}
	}
	if !found {
		t.Fatalf("syntax-level symbol from ill-typed package missing: %v", symbols)
	}
}
