// Package typescript implements a language plugin for JS/TS using a pure-Go
// syntax parser (gotreesitter) for symbols and candidate references. Semantic
// precision is optionally added by an external tsserver engine (P1).
package typescript

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

func init() {
	if err := core.Register(&Plugin{}); err != nil {
		panic(err)
	}
}

// Plugin is the JS/TS language plugin.
type Plugin struct{}

func (p *Plugin) Name() string         { return "typescript" }
func (p *Plugin) Version() string      { return "0.1.0" }
func (p *Plugin) Extensions() []string { return append([]string(nil), codeExtensions...) }

// LooksLike reports whether root looks like a JS/TS workspace.
func (p *Plugin) LooksLike(root string) bool {
	for _, name := range []string{"tsconfig.json", "jsconfig.json", "package.json"} {
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	// Also accept a root with source files but no manifest. Detection only
	// needs a boolean, so stop at the first source file instead of walking
	// the entire tree (which can be very large on a watched monorepo).
	found := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			// Skip heavy/vendor dirs; a manifest would have caught a real
			// project at the root already.
			switch d.Name() {
			case "node_modules", ".git", "dist", "build", ".next", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if isCodeFile(path) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// Test seams (package-level; not safe for parallel tests).
var discoverProjectsForIndex = discoverProjects

// Index indexes JS/TS projects. Each tsconfig.json is one logical package;
// source files outside every project are collected into a syntax-only
// fallback package marked IllTyped.
func (p *Plugin) Index(ctx context.Context, req core.IndexRequest) (core.IndexResult, error) {
	configs, err := discoverProjectsForIndex(req.Root)
	if err != nil {
		return core.IndexResult{}, err
	}
	files, err := discoverCodeFiles(req.Root)
	if err != nil {
		return core.IndexResult{}, err
	}

	// Group files by owning tsconfig; files with none go to the fallback.
	groups := make(map[string][]string) // pkgPath -> files
	fallback := make([]string, 0)
	for _, f := range files {
		cfg := configForFile(f, configs)
		if cfg == nil {
			fallback = append(fallback, f)
			continue
		}
		pkg := packageID(relativeTo(req.Root, cfg.Path))
		groups[pkg] = append(groups[pkg], f)
	}
	if len(fallback) > 0 {
		groups["syntactic"] = append(groups["syntactic"], fallback...)
	}

	// Incremental requests carry explicit pkg paths; filter groups.
	if len(req.Pkgs) > 0 {
		want := make(map[string]bool, len(req.Pkgs))
		for _, p := range req.Pkgs {
			want[p] = true
		}
		for k := range groups {
			if !want[k] {
				delete(groups, k)
			}
		}
	}

	pkgPaths := make([]string, 0, len(groups))
	for k := range groups {
		pkgPaths = append(pkgPaths, k)
	}
	sort.Strings(pkgPaths)

	workers := workerCount(parseJobs(req), len(pkgPaths))
	slots := make([]core.PackageIndex, len(pkgPaths))
	work := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				slots[i] = indexPackage(req.Root, pkgPaths[i], groups[pkgPaths[i]], wantsPrecise(req))
			}
		}()
	}
	for i := range pkgPaths {
		work <- i
	}
	close(work)
	wg.Wait()

	return core.IndexResult{Packages: slots}, nil
}

func indexPackage(root, pkgPath string, files []string, precise bool) core.PackageIndex {
	sort.Strings(files)
	var symbols []core.Symbol
	var refs []core.Reference
	var methodSets []core.MethodSet
	allFacts := make([]gotreesitter.FactSet, 0, len(files))
	relFiles := make([]string, 0, len(files))

	// Pass 1 collects every symbol in the package. Pass 2 resolves identifier
	// occurrences against that complete set so cross-file references work.
	type parsedFile struct {
		rel    string
		data   []byte
		lang   *gotreesitter.Language
		tree   *gotreesitter.Tree
		ranges map[string][2]uint32
		syms   []core.Symbol
	}
	parsed := make([]parsedFile, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		gk := languageFor(file)
		lang := languageOf(gk)
		parser := gotreesitter.NewParser(lang)
		tree, err := parser.Parse(data)
		if err != nil || tree == nil {
			continue
		}
		program, err := newFactProgram(lang, gk)
		if err != nil {
			tree.Release()
			continue
		}
		facts := program.Extract(tree)
		rel := relativeTo(root, file)
		syms, ranges := extractSymbols(pkgPath, rel, data, facts)
		symbols = append(symbols, syms...)
		methodSets = append(methodSets, extractMethodSets(pkgPath, facts, syms)...)
		allFacts = append(allFacts, facts)
		relFiles = append(relFiles, rel)
		parsed = append(parsed, parsedFile{rel: rel, data: data, lang: lang, tree: tree, ranges: ranges, syms: syms})
	}

	for _, pf := range parsed {
		refs = append(refs, extractReferences(pkgPath, pf.rel, pf.data, pf.tree, pf.lang, symbols, pf.ranges)...)
		pf.tree.Release()
	}
	if precise && len(refs) > 0 {
		if refined, err := refineReferences(root, pkgPath, files, refs, symbols); err == nil {
			refs = refined
		}
	}

	// Storage requires unique symbol IDs within a package. Different files
	// may declare the same top-level name in the syntax-only fallback; keep
	// the first occurrence.
	dedup := make([]core.Symbol, 0, len(symbols))
	seenSymbols := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		if seenSymbols[s.ID] {
			continue
		}
		seenSymbols[s.ID] = true
		dedup = append(dedup, s)
	}
	symbols = dedup

	// Same for method sets: a type may appear in more than one file.
	msDedup := make([]core.MethodSet, 0, len(methodSets))
	seenMS := make(map[string]bool, len(methodSets))
	for _, ms := range methodSets {
		if seenMS[ms.TypeSymbolID] {
			continue
		}
		seenMS[ms.TypeSymbolID] = true
		msDedup = append(msDedup, ms)
	}
	methodSets = msDedup

	illTyped := pkgPath == "syntactic" // no tsconfig => no semantic guarantee
	summary := buildSummary(pkgPath, relFiles, allFacts, illTyped)
	return core.PackageIndex{
		PkgPath:    pkgPath,
		Symbols:    symbols,
		References: refs,
		MethodSets: methodSets,
		Summary:    summary,
	}
}

func discoverCodeFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "node_modules" || base == "dist" || base == "build" ||
				base == ".next" || base == "out" || base == "coverage" ||
				base == ".git" || base == ".codemap" {
				return filepath.SkipDir
			}
			return nil
		}
		if isCodeFile(path) {
			if abs, err := filepath.Abs(path); err == nil {
				out = append(out, filepath.ToSlash(abs))
			} else {
				out = append(out, filepath.ToSlash(path))
			}
		}
		return nil
	})
	return out, err
}

func relativeTo(root, path string) string {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(r)
}

func workerCount(jobs, units int) int {
	if units <= 0 {
		return 0
	}
	if jobs <= 0 {
		jobs = 4
	}
	if jobs > units {
		jobs = units
	}
	if jobs < 1 {
		jobs = 1
	}
	return jobs
}

func parseJobs(req core.IndexRequest) int {
	n, err := strconv.Atoi(req.Config["jobs"])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func wantsPrecise(req core.IndexRequest) bool {
	return strings.EqualFold(req.Config["precise"], "true")
}
