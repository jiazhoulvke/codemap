package incremental

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/storage"
)

func TestAffectedPackagesKnownAndNew(t *testing.T) {
	db, dir := newTestTree(t)
	addFile(t, db, dir, "a.go", "package a\n", "example.com/a")

	pkgs, err := AffectedPackages(dir, db, []Change{{Path: "a.go", Kind: "modified"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0] != "example.com/a" {
		t.Fatalf("known file packages = %v", pkgs)
	}

	// A new file with no files-table row is mapped through file=... loading.
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgs, err = AffectedPackages(dir, db, []Change{{Path: "new.go", Kind: "new"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0] != "example.com/x" {
		t.Fatalf("new file packages = %v", pkgs)
	}
}

func TestFindImporters(t *testing.T) {
	db, _ := newTestTree(t)
	for _, row := range [][3]string{
		{"example.com/a", `["example.com/base"]`, "h1"},
		{"example.com/b", `["example.com/base","fmt"]`, "h2"},
		{"example.com/c", `["fmt"]`, "h3"},
	} {
		if _, err := db.Exec(
			`INSERT INTO packages(pkg_path,language,export_hash,deps,ill_typed,indexed_at) VALUES(?,?,?,?,0,1)`,
			row[0], "go", row[2], row[1],
		); err != nil {
			t.Fatal(err)
		}
	}
	got, err := FindImporters(db, "example.com/base")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "example.com/a" || got[1] != "example.com/b" {
		t.Fatalf("importers = %v", got)
	}
}

func TestConfigChangedAndManifest(t *testing.T) {
	db, _ := newTestTree(t)
	if err := storage.SetMeta(db, "build_tags", "linux"); err != nil {
		t.Fatal(err)
	}
	changed, err := ConfigChanged(db, map[string]string{"build_tags": "linux"})
	if err != nil || changed {
		t.Fatalf("same config changed=%v err=%v", changed, err)
	}
	changed, err = ConfigChanged(db, map[string]string{"build_tags": "darwin"})
	if err != nil || !changed {
		t.Fatalf("different config changed=%v err=%v", changed, err)
	}
	if !IsManifestChange([]Change{{Path: "go.mod", Kind: "modified"}}) {
		t.Fatal("go.mod change must be detected")
	}
	if IsManifestChange([]Change{{Path: "a.go", Kind: "modified"}}) {
		t.Fatal("plain source change must not be a manifest change")
	}
}

func TestVueFileDetectionAndPackageMapping(t *testing.T) {
	if !isJSOrTS("src/Widget.vue") {
		t.Fatal(".vue must be classified as a JS/TS source for package mapping")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tsconfig.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := tsconfigPackage(dir, "src/Widget.vue"); got != "tsconfig" {
		t.Fatalf("tsconfigPackage(.vue) = %q, want tsconfig", got)
	}
}

func TestPHPDetectionAndPackageMapping(t *testing.T) {
	if !isPHP("src/Foo.php") || !isPHP("index.phtml") {
		t.Fatal("PHP extensions must be classified as PHP sources")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := composerPackage(dir, "src/Foo.php"); got != "composer" {
		t.Fatalf("composerPackage = %q, want composer", got)
	}
	if IsManifestChange([]Change{{Path: "composer.json", Kind: "modified"}}) != true {
		t.Fatal("composer.json must be a manifest change")
	}
}

func TestDependencyPackageIDMirrors(t *testing.T) {
	dir := t.TempDir()
	// TS: node_modules/pkg/package.json -> dep:pkg
	os.MkdirAll(filepath.Join(dir, "node_modules", "react"), 0o755)
	os.WriteFile(filepath.Join(dir, "node_modules", "react", "package.json"), []byte(`{"name":"react"}`), 0o644)
	if got := tsconfigPackage(dir, "node_modules/react/index.js"); got != "dep:react" {
		t.Fatalf("tsconfigPackage dep = %q, want dep:react", got)
	}
	// PHP: vendor/vendor/pkg/composer.json -> vendor:vendor/pkg
	os.MkdirAll(filepath.Join(dir, "vendor", "acme", "lib"), 0o755)
	os.WriteFile(filepath.Join(dir, "vendor", "acme", "lib", "composer.json"), []byte(`{}`), 0o644)
	if got := composerPackage(dir, "vendor/acme/lib/src/X.php"); got != "vendor:acme/lib" {
		t.Fatalf("composerPackage vendor = %q, want vendor:acme/lib", got)
	}
	if !IsManifestChange([]Change{{Path: "package-lock.json", Kind: "modified"}}) {
		t.Fatal("npm lockfile must be a manifest change")
	}
}

func TestPythonDetectionAndPackageMapping(t *testing.T) {
	if !isPython("src/a.py") || !isPython("src/a.pyi") {
		t.Fatal("Python extensions must be classified as Python sources")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname=\"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := pyprojectPackage(dir, "src/demo/core.py"); got != "pyproject" {
		t.Fatalf("pyprojectPackage = %q, want pyproject", got)
	}
	if !IsManifestChange([]Change{{Path: "pyproject.toml", Kind: "modified"}}) {
		t.Fatal("pyproject.toml must be a manifest change")
	}
	if !IsManifestChange([]Change{{Path: "requirements.txt", Kind: "modified"}}) {
		t.Fatal("requirements.txt must be a manifest change")
	}
}
