package typescript

import (
	"context"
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

func TestPluginIndexesTSProject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{"compilerOptions":{"strict":true},"include":["**/*.ts"]}`)
	writeFile(t, root, "model.ts", `export interface User { id: number }
export class UserService { getUser(id: number): User { return { id }; } }
export const VERSION = "1";
export function greet(u: User): string { return "hi"; }
`)
	writeFile(t, root, "app.ts", `import { greet } from "./model";
export function run() { return greet(null as any); }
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
	if pkg.PkgPath != "tsconfig" {
		t.Fatalf("pkg = %q, want tsconfig", pkg.PkgPath)
	}
	want := map[string]bool{
		"ts:tsconfig#User": true, "ts:tsconfig#UserService": true,
		"ts:tsconfig#UserService.getUser": true, "ts:tsconfig#VERSION": true,
		"ts:tsconfig#greet": true, "ts:tsconfig#run": true,
	}
	for _, s := range pkg.Symbols {
		delete(want, s.ID)
	}
	if len(want) != 0 {
		t.Fatalf("missing symbols: %v", want)
	}
	// Cross-file reference: app.ts calls greet from model.ts.
	found := false
	for _, r := range pkg.References {
		if r.ToSymbolID == "ts:tsconfig#greet" && r.File == "app.ts" {
			found = true
		}
	}
	if !found {
		t.Fatal("no cross-file reference to greet in app.ts")
	}
}

func TestFilterSkipsNonIndexedFiles(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"src/main.ts", true},
		{"src/main.tsx", true},
		{"src/main.test.ts", false},
		{"src/main.spec.tsx", false},
		{"src/types.d.ts", false},
		{"node_modules/pkg/index.ts", false},
		{"dist/out.js", false},
		{"README.md", false},
	} {
		if got := isCodeFile(tc.path); got != tc.want {
			t.Errorf("isCodeFile(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestStripJSONCommentsKeepsPaths(t *testing.T) {
	in := "{\n // comment\n \"paths\": { \"@/*\": [\"./*\"] }, /* block */ \"strict\": true,\n}"
	got := stripJSONComments(in)
	if !strings.Contains(got, `"@/*"`) || !strings.Contains(got, `"./*"`) {
		t.Fatalf("path values corrupted by comment stripping: %q", got)
	}
	if strings.Contains(got, "comment") || strings.Contains(got, "block") {
		t.Fatalf("comments not stripped: %q", got)
	}
}
