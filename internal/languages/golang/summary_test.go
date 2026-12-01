package golang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

func copyFixtureTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func exportHashOf(t *testing.T, dir string) string {
	t.Helper()
	cfg := &packages.Config{Mode: loadMode(false), Dir: dir, Tests: false}
	pkgs, err := packages.Load(cfg, "example.com/fixture/p00")
	if err != nil || len(pkgs) == 0 {
		t.Fatalf("load failed: %v", err)
	}
	return buildSummary(pkgs[0], dir).ExportHash
}

func TestExportHashUnchangedByFunctionBodyEdit(t *testing.T) {
	src := fixtureRoot(t)
	dir := t.TempDir()
	copyFixtureTree(t, src, dir)

	before := exportHashOf(t, dir)

	path := filepath.Join(dir, "p00", "types.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "return 42", "return 43", 1)
	if edited == string(data) {
		t.Fatal("fixture body text not found")
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	after := exportHashOf(t, dir)
	if before != after {
		t.Fatalf("export hash changed on function-body edit: %s -> %s", before, after)
	}
}

func TestExportHashChangedBySignatureEdit(t *testing.T) {
	dir := t.TempDir()
	copyFixtureTree(t, fixtureRoot(t), dir)
	before := exportHashOf(t, dir)

	path := filepath.Join(dir, "p00", "types.go")
	data, _ := os.ReadFile(path)
	edited := strings.Replace(string(data), "func New(name string) Impl", "func New(name string, extra int) Impl", 1)
	if edited == string(data) {
		t.Fatal("fixture signature text not found")
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	after := exportHashOf(t, dir)
	if before == after {
		t.Fatal("export hash must change when an exported signature changes")
	}
}
