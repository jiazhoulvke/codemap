package typescript

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
		{"src/Widget.vue", true},
		{"src/Widget.test.vue", false},
		{"src/Widget.spec.vue", false},
		{"src/main.test.ts", false},
		{"src/main.spec.tsx", false},
		{"src/types.d.ts", false},
		{"node_modules/pkg/index.ts", true},   // selected by dep BFS, not by isCodeFile
		{"node_modules/pkg/index.d.ts", true}, // .d.ts allowed inside the dependency tree
		{"src/types.d.ts", false},             // workspace .d.ts still excluded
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

func TestMalformedTSConfigWarns(t *testing.T) {
	orig := warnf
	defer func() { warnf = orig }()
	var warnings []string
	warnf = func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}

	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{ "compilerOptions": }`) // malformed
	writeFile(t, root, "a.ts", `export const A = 1;`)

	configs, err := discoverProjects(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 0 {
		t.Fatalf("malformed config should be skipped, got %d", len(configs))
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "tsconfig.json") {
		t.Fatalf("expected warning about malformed tsconfig, got %v", warnings)
	}
}

func TestAppendRemainingCap(t *testing.T) {
	refs := make([]core.Reference, 600)
	for i := range refs {
		refs[i].ToSymbolID = strconv.Itoa(i)
	}
	kept := []core.Reference{refs[0], refs[1]} // two checked/kept refs

	got := appendRemaining(kept, refs, 500)
	if len(got) != 2+(600-500) {
		t.Fatalf("got %d refs, want %d", len(got), 2+100)
	}
	// No duplicates of the first 500; the tail starts at index 500.
	seen := map[string]bool{}
	for _, r := range got {
		if seen[r.ToSymbolID] {
			t.Fatalf("duplicate ref %s", r.ToSymbolID)
		}
		seen[r.ToSymbolID] = true
	}
	if !seen["500"] || !seen["599"] || seen["499"] {
		t.Fatalf("wrong tail retained: 499=%t 500=%t 599=%t", seen["499"], seen["500"], seen["599"])
	}
}

func TestLooksLikeTS(t *testing.T) {
	root := t.TempDir()
	p := &Plugin{}
	if p.LooksLike(root) {
		t.Fatal("empty dir should not look like TS")
	}
	writeFile(t, root, "package.json", `{"name":"x"}`)
	if !p.LooksLike(root) {
		t.Fatal("package.json should be detected as TS")
	}
}

func TestLanguageForJSX(t *testing.T) {
	for _, tc := range []struct {
		file string
		want grammarKind
	}{
		{"a.tsx", grammarTSX},
		{"a.jsx", grammarJS},
		{"a.js", grammarJS},
		{"a.mjs", grammarJS},
		{"a.cjs", grammarJS},
		{"a.ts", grammarTS},
		{"a.mts", grammarTS},
		{"a.cts", grammarTS},
		{"a.vue", grammarVue},
	} {
		if got := languageFor(tc.file); got != tc.want {
			t.Errorf("languageFor(%q) = %v, want %v", tc.file, got, tc.want)
		}
	}
}

func TestPluginIndexesVueSFC(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{"compilerOptions":{"strict":true}}`)
	writeFile(t, root, "Widget.vue", `<template>
  <div>{{ msg }}</div>
</template>
<script setup lang="ts">
const msg = "hi"
function greet(name: string): string { return "hi " + name }
export const VERSION = 1
</script>
<style scoped>
div { color: red; }
</style>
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
	want := map[string]bool{
		"ts:tsconfig#msg": true, "ts:tsconfig#greet": true, "ts:tsconfig#VERSION": true,
	}
	for _, s := range pkg.Symbols {
		delete(want, s.ID)
		if s.File != "Widget.vue" {
			t.Errorf("symbol %s file = %q, want Widget.vue", s.ID, s.File)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing symbols: %v", want)
	}
	// const msg is on line 5 of the whole SFC.
	for _, s := range pkg.Symbols {
		if s.ID == "ts:tsconfig#msg" && s.Line != 5 {
			t.Errorf("msg line = %d, want 5", s.Line)
		}
	}
	// files table entry for the SFC must exist.
	found := false
	for _, f := range pkg.Summary.Files {
		if f == "Widget.vue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Widget.vue missing from Summary.Files: %v", pkg.Summary.Files)
	}
}

func TestVueScriptOffset(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{}`)
	writeFile(t, root, "Multi.vue", `<template>
  <div />
</template>
<script>
const first = 1
</script>
<script setup lang="js">
const second = 2
</script>
`)

	p := &Plugin{}
	res, err := p.Index(context.Background(), core.IndexRequest{Root: root, Config: map[string]string{"jobs": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range res.Packages[0].Symbols {
		got[s.ID] = s.Line
	}
	if got["ts:tsconfig#first"] != 5 {
		t.Errorf("first line = %d, want 5", got["ts:tsconfig#first"])
	}
	if got["ts:tsconfig#second"] != 8 {
		t.Errorf("second line = %d, want 8", got["ts:tsconfig#second"])
	}
}

func TestVueNoScript(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "tsconfig.json", `{}`)
	writeFile(t, root, "Static.vue", `<template><div>hello</div></template>
<style>div { color: red }</style>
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
	if len(pkg.Symbols) != 0 {
		t.Fatalf("no-script SFC produced symbols: %v", pkg.Symbols)
	}
	found := false
	for _, f := range pkg.Summary.Files {
		if f == "Static.vue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Static.vue missing from Summary.Files: %v", pkg.Summary.Files)
	}
}

func TestVueScriptBlocksAttributes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		src       string
		wantLen   int
		wantLang  string
		wantGk    grammarKind
		wantSetup bool
	}{
		{"quoted lang", `<script lang="js">const a=1</script>`, 1, "js", grammarJS, false},
		{"single quoted lang", `<script lang='js'>const a=1</script>`, 1, "js", grammarJS, false},
		{"unquoted lang", `<script lang=js>const a=1</script>`, 1, "js", grammarJS, false},
		{"setup after lang", `<script lang="ts" setup>const a=1</script>`, 1, "ts", grammarTS, true},
		{"setup before lang", `<script setup lang="js">const a=1</script>`, 1, "js", grammarJS, true},
		{"bare setup", `<script setup>const a=1</script>`, 1, "", grammarTS, true},
		{"src no raw text", `<script src="./x.js"></script>`, 0, "", grammarTS, false},
		{"tsx lang", `<script lang="tsx">const a=1</script>`, 1, "tsx", grammarTSX, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, ok := vueScriptBlocks([]byte(tc.src))
			if !ok {
				t.Fatal("vue parse failed")
			}
			if len(blocks) != tc.wantLen {
				t.Fatalf("blocks = %d, want %d", len(blocks), tc.wantLen)
			}
			if tc.wantLen == 0 {
				return
			}
			b := blocks[0]
			if b.Lang != tc.wantLang {
				t.Errorf("lang = %q, want %q", b.Lang, tc.wantLang)
			}
			if b.Setup != tc.wantSetup {
				t.Errorf("setup = %t, want %t", b.Setup, tc.wantSetup)
			}
			if got := grammarForVueLang(b.Lang); got != tc.wantGk {
				t.Errorf("grammar = %v, want %v", got, tc.wantGk)
			}
		})
	}
}
