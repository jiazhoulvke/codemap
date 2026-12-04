// Package php implements a language plugin for PHP using a pure-Go
// tree-sitter parser (gotreesitter) for symbols and candidate references.
// Semantic precision via phpactor/intelephense is out of scope for P0.
package php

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

// Plugin is the PHP language plugin.
type Plugin struct{}

func (p *Plugin) Name() string         { return "php" }
func (p *Plugin) Version() string      { return "0.1.0" }
func (p *Plugin) Extensions() []string { return append([]string(nil), codeExtensions...) }

// LooksLike reports whether root looks like a PHP workspace.
//
// It deliberately defers to JS/TS when both manifests exist: DetectLanguage
// orders plugins by name and "php" < "typescript", so without this guard a
// full-stack Laravel + Vue repo would be indexed entirely as PHP. Such repos
// can still index PHP by passing --language php explicitly.
func (p *Plugin) LooksLike(root string) bool {
	for _, name := range []string{"package.json", "tsconfig.json", "jsconfig.json"} {
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && !st.IsDir() {
			return false
		}
	}
	if st, err := os.Stat(filepath.Join(root, "composer.json")); err == nil && !st.IsDir() {
		return true
	}
	// No source-file fallback: PHP script directories lack a reliable
	// characteristic, so a false positive would be costly. Projects without
	// composer.json must pass --language php explicitly.
	return false
}

// Test seams (package-level; not safe for parallel tests).
var discoverProjectsForIndex = discoverProjects

// buildGroups discovers files, selects depth-limited vendor dependencies, and
// groups files into logical packages.
func buildGroups(req core.IndexRequest) (map[string][]string, map[string]bool, error) {
	configs, err := discoverProjectsForIndex(req.Root)
	if err != nil {
		return nil, nil, err
	}
	files, err := discoverCodeFiles(req.Root)
	if err != nil {
		return nil, nil, err
	}

	// depFiles maps an absolute source file to its dep package ID. Only files
	// in autoload-declared source paths are included; vendor tests/examples
	// under autoload-dev are deliberately dropped.
	depFiles := make(map[string]string)
	depImports := make(map[string]bool)
	if wantsIndexDeps(req) {
		deps, err := discoverDeps(req.Root)
		if err == nil {
			selected, reachable := selectDeps(req.Root, files, deps, depDepthLimit(req))
			for _, d := range selected {
				for _, f := range depSourceFiles(d) {
					depFiles[f] = d.ID
				}
			}
			depImports = reachable
		}
	}

	groups := make(map[string][]string)
	fallback := make([]string, 0)
	for _, f := range files {
		depPkg := depFiles[f]
		if depPkg != "" {
			groups[depPkg] = append(groups[depPkg], f)
			continue
		}
		if isInVendor(f) {
			// A vendor file outside autoload paths (e.g. autoload-dev tests)
			// is not indexed.
			continue
		}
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
	if len(req.Pkgs) > 0 {
		want := make(map[string]bool, len(req.Pkgs))
		for _, name := range req.Pkgs {
			want[name] = true
		}
		for k := range groups {
			if !want[k] {
				delete(groups, k)
			}
		}
	}
	return groups, depImports, nil
}

// Index returns all packages at once. Prefer StreamIndex for large trees.
func (p *Plugin) Index(ctx context.Context, req core.IndexRequest) (core.IndexResult, error) {
	groups, depImports, err := buildGroups(req)
	if err != nil {
		return core.IndexResult{}, err
	}
	paths := sortedPkgPaths(groups)
	workers := workerCount(parseJobs(req), len(paths))
	slots := make([]core.PackageIndex, len(paths))
	work := make(chan int)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				slots[idx] = indexPackage(req.Root, paths[idx], groups[paths[idx]], depImports)
			}
		}()
	}
	for i := range paths {
		work <- i
	}
	close(work)
	wg.Wait()
	return core.IndexResult{Packages: slots}, nil
}

// StreamIndexPaths returns package paths without extracting symbols.
func (p *Plugin) StreamIndexPaths(ctx context.Context, req core.IndexRequest) ([]string, error) {
	groups, _, err := buildGroups(req)
	if err != nil {
		return nil, err
	}
	return sortedPkgPaths(groups), nil
}

// StreamIndex emits one package at a time for immediate persistence.
func (p *Plugin) StreamIndex(ctx context.Context, req core.IndexRequest, emit func(core.PackageIndex) error) error {
	groups, depImports, err := buildGroups(req)
	if err != nil {
		return err
	}
	for _, path := range sortedPkgPaths(groups) {
		pkg := indexPackage(req.Root, path, groups[path], depImports)
		if err := emit(pkg); err != nil {
			return err
		}
	}
	return nil
}

func sortedPkgPaths(groups map[string][]string) []string {
	out := make([]string, 0, len(groups))
	for k := range groups {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func discoverCodeFiles(root string) ([]string, error) {
	out := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", ".codemap", "dist", "build", "out":
				return filepath.SkipDir
			}
			return nil
		}
		if isCodeFile(path) {
			abs, err := filepath.Abs(path)
			if err != nil {
				return nil
			}
			out = append(out, filepath.ToSlash(abs))
		}
		return nil
	})
	return out, err
}

func parseJobs(req core.IndexRequest) int {
	n, err := strconv.Atoi(req.Config["jobs"])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func workerCount(jobs, packages int) int {
	if packages == 0 {
		return 1
	}
	if jobs > 0 && jobs < packages {
		return jobs
	}
	if packages < 4 {
		return packages
	}
	return 4
}

func indexPackage(root, pkgPath string, files []string, depImports map[string]bool) core.PackageIndex {
	sort.Strings(files)
	var symbols []core.Symbol
	var refs []core.Reference
	var methodSets []core.MethodSet
	relFiles := make([]string, 0, len(files))
	interfaces := make(map[string]bool)

	// Pass 1: collect every symbol, releasing each file's AST immediately.
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		lang := language()
		tree, err := gotreesitter.NewParser(lang).Parse(data)
		if err != nil || tree == nil {
			continue
		}
		program, err := newFactProgram(lang)
		if err != nil {
			tree.Release()
			continue
		}
		facts := program.Extract(tree)
		rel := relativeTo(root, file)
		starts := lineStarts(data)
		syms, _ := extractSymbols(pkgPath, rel, data, facts, lang, starts, tree)
		for name := range interfaceNames(tree, lang, data) {
			interfaces[name] = true
		}
		symbols = append(symbols, syms...)
		methodSets = append(methodSets, extractMethodSets(pkgPath, facts, syms)...)
		relFiles = append(relFiles, rel)
		tree.Release()
	}

	// Dependency packages only need symbols; workspace packages get the full
	// two-pass reference extraction.
	if !strings.HasPrefix(pkgPath, "vendor:") {
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			lang := language()
			tree, err := gotreesitter.NewParser(lang).Parse(data)
			if err != nil || tree == nil {
				continue
			}
			program, err := newFactProgram(lang)
			if err != nil {
				tree.Release()
				continue
			}
			facts := program.Extract(tree)
			rel := relativeTo(root, file)
			starts := lineStarts(data)
			_, ranges := extractSymbols(pkgPath, rel, data, facts, lang, starts, tree)
			refs = append(refs, extractReferences(pkgPath, rel, data, tree, lang, symbols, ranges, starts, interfaces)...)
			tree.Release()
		}
	}

	seenSymbols := make(map[string]bool, len(symbols))
	dedup := make([]core.Symbol, 0, len(symbols))
	for _, s := range symbols {
		if seenSymbols[s.ID] {
			continue
		}
		seenSymbols[s.ID] = true
		dedup = append(dedup, s)
	}
	symbols = dedup

	seenMS := make(map[string]bool, len(methodSets))
	msDedup := make([]core.MethodSet, 0, len(methodSets))
	for _, ms := range methodSets {
		if seenMS[ms.TypeSymbolID] {
			continue
		}
		seenMS[ms.TypeSymbolID] = true
		msDedup = append(msDedup, ms)
	}

	imports := make([]string, 0)
	if !strings.HasPrefix(pkgPath, "vendor:") {
		for id := range depImports {
			imports = append(imports, id)
		}
	}
	summary := buildSummary(pkgPath, relFiles, symbols, false)
	summary.Imports = imports
	return core.PackageIndex{
		PkgPath:    pkgPath,
		Symbols:    symbols,
		References: refs,
		MethodSets: msDedup,
		Summary:    summary,
	}
}
