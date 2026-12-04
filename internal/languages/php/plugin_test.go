package php

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func TestPluginIndexesPHPProject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "composer.json", `{"name":"acme/demo"}`)
	writeFile(t, root, "src/User.php", `<?php
namespace App;
interface Greeter { public function greet(string $n): string; }
class UserService implements Greeter {
    private const VERSION = "1.0";
    public string $name = "x";
    public function greet(string $n): string { return helper($n); }
}
function helper(string $s): string { return "hi " . $s; }
`)
	writeFile(t, root, "src/app.php", `<?php
$svc = new \App\UserService();
echo $svc->greet('world');
`)

	p := &Plugin{}
	res, err := p.Index(context.Background(), core.IndexRequest{Root: root, Config: map[string]string{"jobs": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 {
		t.Fatalf("packages = %d, want 1", len(res.Packages))
	}
	pkg := res.Packages[0]
	if pkg.PkgPath != "composer" {
		t.Fatalf("pkg = %q, want composer", pkg.PkgPath)
	}
	want := map[string]bool{
		"php:composer#Greeter":             true,
		"php:composer#UserService":         true,
		"php:composer#UserService.greet":   true, // container recovered
		"php:composer#UserService.VERSION": true, // class const container-qualified
		"php:composer#$name":               true,
		"php:composer#helper":              true,
	}
	for _, s := range pkg.Symbols {
		delete(want, s.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing symbols: %v", want)
	}

	// Both Greeter.greet and UserService.greet are named "greet"; the
	// concrete class method must win over the interface signature.
	found := false
	for _, r := range pkg.References {
		if r.File == "src/app.php" && r.Line == 3 && r.ToSymbolID == "php:composer#UserService.greet" {
			found = true
		}
	}
	if !found {
		t.Fatal("call must resolve to the concrete UserService.greet")
	}
}

func TestLooksLikePHP(t *testing.T) {
	root := t.TempDir()
	p := &Plugin{}
	if p.LooksLike(root) {
		t.Fatal("empty dir should not look like PHP")
	}
	writeFile(t, root, "composer.json", `{"name":"a/b"}`)
	if !p.LooksLike(root) {
		t.Fatal("composer.json should be detected as PHP")
	}
	// Mixed manifests defer to TypeScript.
	writeFile(t, root, "package.json", `{"name":"vue"}`)
	if p.LooksLike(root) {
		t.Fatal("mixed composer.json + package.json should defer to TypeScript")
	}
}

func TestPHPLanguageOf(t *testing.T) {
	if !isCodeFile("src/A.php") {
		t.Fatal(".php should be indexed")
	}
	if !isCodeFile("src/A.phtml") {
		t.Fatal(".phtml should be indexed")
	}
	if !isCodeFile("vendor/pkg/A.php") {
		t.Fatal("vendor files are allowed by isCodeFile; the dep BFS selects them")
	}
	if isCodeFile("src/A.php.bak") {
		t.Fatal("non-PHP files must be excluded")
	}
}

func TestPHPPackageIDMirror(t *testing.T) {
	if got := packageID("composer.json"); got != "composer" {
		t.Fatalf("root packageID = %q, want composer", got)
	}
	if got := packageID("packages/api/composer.json"); got != "composer:packages/api" {
		t.Fatalf("nested packageID = %q", got)
	}
}

func TestMalformedComposerWarns(t *testing.T) {
	orig := warnf
	defer func() { warnf = orig }()
	var warnings []string
	warnf = func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}
	root := t.TempDir()
	writeFile(t, root, "composer.json", `{ not json`)
	if _, err := discoverProjects(root); err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "composer.json") {
		t.Fatalf("expected warning, got %v", warnings)
	}
}

func TestExportHashIncludesQueryRecoveredSymbols(t *testing.T) {
	hashFor := func(src string) string {
		root := t.TempDir()
		writeFile(t, root, "composer.json", `{"name":"a"}`)
		writeFile(t, root, "a.php", src)
		res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{Root: root, Config: map[string]string{"jobs": "1"}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Packages[0].Summary.ExportHash
	}
	before := hashFor(`<?php class C { const A = 1; }`)
	after := hashFor(`<?php class C { const A = 999999; }`)
	if before == after {
		t.Fatal("changing a class constant must change ExportHash")
	}
	// A body-only change must not invalidate importers.
	body := hashFor(`<?php class C { const A = 1; function f(){ return 1; } }`)
	body2 := hashFor(`<?php class C { const A = 1; function f(){ return 2; } }`)
	if body != body2 {
		t.Fatal("body-only change must not change ExportHash")
	}
}
