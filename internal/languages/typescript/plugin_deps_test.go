package typescript

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// TestDepsDepthLimit builds a synthetic node_modules tree:
//
//	workspace -> a (depth1) -> b (depth2) -> c (depth3)
//
// and verifies that limiting depth excludes deeper packages from indexing.
func TestDepsDepthLimit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{"compilerOptions":{}}`)
	writeFile(t, root, "index.ts", `import { A } from "a";`)

	mkPkg := func(name, src string) {
		dir := filepath.Join(root, "node_modules", filepath.FromSlash(name))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "package.json", `{"name":"`+name+`"}`)
		writeFile(t, dir, "index.d.ts", src)
	}
	mkPkg("a", `import { B } from "b"; export declare const A: number;`)
	mkPkg("b", `import { C } from "c"; export declare const B: number;`)
	mkPkg("c", `export declare const C: number;`)

	for _, tc := range []struct {
		limit int
		want  map[string]bool
	}{
		{1, map[string]bool{"tsconfig": true, "dep:a": true}},
		{2, map[string]bool{"tsconfig": true, "dep:a": true, "dep:b": true}},
		{3, map[string]bool{"tsconfig": true, "dep:a": true, "dep:b": true, "dep:c": true}},
	} {
		res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
			Root:   root,
			Config: map[string]string{"jobs": "1", "index_deps": "true", "dep_depth": strconv.Itoa(tc.limit)},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]bool)
		for _, p := range res.Packages {
			got[p.PkgPath] = true
		}
		if len(got) != len(tc.want) {
			t.Fatalf("limit=%d packages=%v, want %v", tc.limit, got, tc.want)
		}
		for k := range tc.want {
			if !got[k] {
				t.Errorf("limit=%d missing %q", tc.limit, k)
			}
		}
	}
}

func TestNoIndexDepsSkipsDependencies(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{"compilerOptions":{}}`)
	writeFile(t, root, "index.ts", `import { A } from "a";`)
	dir := filepath.Join(root, "node_modules", "a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "package.json", `{"name":"a"}`)
	writeFile(t, dir, "index.d.ts", `export declare const A: number;`)

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root:   root,
		Config: map[string]string{"jobs": "1", "index_deps": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 || res.Packages[0].PkgPath != "tsconfig" {
		t.Fatalf("--no-index-deps packages = %v", res.Packages)
	}
}
