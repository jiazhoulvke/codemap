package python

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPluginIndexesPythonProject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pyproject.toml", `[project]
name = "demo"
`)
	writeFile(t, root, "pkg/__init__.py", `from .core import helper
`)
	writeFile(t, root, "pkg/core.py", `VERSION = 1

class Base:
    def meth(self): pass
    class Inner:
        def deep(self): pass

def helper(a: int) -> str:
    return str(a)

def caller():
    helper(1)
`)

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root:   root,
		Config: map[string]string{"jobs": "1", "index_deps": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 {
		t.Fatalf("packages = %d, want 1", len(res.Packages))
	}
	pkg := res.Packages[0]
	if pkg.PkgPath != "pyproject" {
		t.Fatalf("pkg = %q, want pyproject", pkg.PkgPath)
	}
	want := map[string]bool{
		"python:pyproject#VERSION":         true,
		"python:pyproject#Base":            true,
		"python:pyproject#Base.Inner":      true,
		"python:pyproject#Base.meth":       true,
		"python:pyproject#Base.Inner.deep": true,
		"python:pyproject#helper":          true, // top-level from Signatures
		"python:pyproject#caller":          true,
	}
	for _, s := range pkg.Symbols {
		delete(want, s.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing symbols: %v", want)
	}
	found := false
	for _, r := range pkg.References {
		if r.ToSymbolID == "python:pyproject#helper" && r.FromSymbolID == "python:pyproject#caller" {
			found = true
		}
	}
	if !found {
		t.Fatal("no call edge caller -> helper")
	}
}

func TestPyiDedup(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pyproject.toml", `[project]
name = "demo"
`)
	writeFile(t, root, "pkg/core.py", `def foo(): return 1`)
	writeFile(t, root, "pkg/core.pyi", `def foo() -> int: ...`)

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root: root, Config: map[string]string{"jobs": "1", "index_deps": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, s := range res.Packages[0].Symbols {
		if s.Name == "foo" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("foo symbol count = %d, want 1", count)
	}
}

func TestLooksLikePython(t *testing.T) {
	root := t.TempDir()
	p := &Plugin{}
	if p.LooksLike(root) {
		t.Fatal("empty dir should not look like Python")
	}
	writeFile(t, root, "pyproject.toml", `[project]
name="demo"
`)
	if !p.LooksLike(root) {
		t.Fatal("pyproject.toml should be detected as Python")
	}
	writeFile(t, root, "package.json", `{}`)
	if p.LooksLike(root) {
		t.Fatal("mixed pyproject + package.json should defer to TypeScript")
	}
}

func TestPythonDepsBFS(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pyproject.toml", "[project]\nname=\"app\"\n")
	writeFile(t, root, "app.py", `from requests.api import get

def run():
    get()
`)
	mk := func(name string) {
		dir := filepath.Join(root, "venv", "Lib", "site-packages", name+"-1.0.dist-info")
		writeFile(t, dir, "METADATA", "Name: "+name+"\nVersion: 1.0\n")
		pkg := filepath.Join(root, "venv", "Lib", "site-packages", name)
		writeFile(t, pkg, "__init__.py", "def "+name+"(): pass\n")
	}
	mk("requests")

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root:   root,
		Config: map[string]string{"jobs": "1", "index_deps": "true", "dep_depth": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range res.Packages {
		if p.PkgPath == "dep:requests" {
			found = true
		}
		if p.PkgPath == "pyproject" {
			deps := p.Summary.Imports
			if len(deps) != 1 || deps[0] != "dep:requests" {
				t.Fatalf("Summary.Imports = %v, want [dep:requests]", deps)
			}
		}
	}
	if !found {
		t.Fatal("dep:requests not indexed")
	}
}

func TestNoIndexDepsSkipsDeps(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pyproject.toml", "[project]\nname=\"app\"\n")
	writeFile(t, root, "app.py", "import requests\n")
	dir := filepath.Join(root, "venv", "Lib", "site-packages", "requests-1.0.dist-info")
	writeFile(t, dir, "METADATA", "Name: requests\n")
	writeFile(t, filepath.Join(root, "venv", "Lib", "site-packages", "requests"), "__init__.py", "def get(): pass\n")

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root: root, Config: map[string]string{"jobs": "1", "index_deps": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 || res.Packages[0].PkgPath != "pyproject" {
		t.Fatalf("--no-index-deps packages = %v", res.Packages)
	}
}
