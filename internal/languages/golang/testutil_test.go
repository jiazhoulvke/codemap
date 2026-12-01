package golang

import (
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/tools/go/packages"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "testdata", "fixture"))
}

func loadFixturePkg(t *testing.T, pattern string) *packages.Package {
	t.Helper()
	cfg := &packages.Config{
		Mode:  loadMode(false),
		Dir:   fixtureRoot(t),
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, pattern)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 {
		t.Fatalf("no package loaded for %q", pattern)
	}
	if len(pkgs[0].Errors) > 0 {
		t.Logf("package %q has errors (tolerated): %v", pattern, pkgs[0].Errors)
	}
	return pkgs[0]
}
