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

// Index indexes PHP projects. Each composer.json is one logical package;
// files outside every project are collected into a syntax-only fallback.
func (p *Plugin) Index(ctx context.Context, req core.IndexRequest) (core.IndexResult, error) {
	configs, err := discoverProjectsForIndex(req.Root)
	if err != nil {
		return core.IndexResult{}, err
	}
	files, err := discoverCodeFiles(req.Root)
	if err != nil {
		return core.IndexResult{}, err
	}

	groups := make(map[string][]string)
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

	pkgPaths := make([]string, 0, len(groups))
	for k := range groups {
		pkgPaths = append(pkgPaths, k)
	}
	sort.Strings(pkgPaths)

	workers := workerCount(parseJobs(req), len(pkgPaths))
	slots := make([]core.PackageIndex, len(pkgPaths))
	work := make(chan int)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				slots[idx] = indexPackage(req.Root, pkgPaths[idx], groups[pkgPaths[idx]])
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

func discoverCodeFiles(root string) ([]string, error) {
	out := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", ".git", ".codemap", "dist", "build", "out":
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

func indexPackage(root, pkgPath string, files []string) core.PackageIndex {
	sort.Strings(files)
	var symbols []core.Symbol
	var refs []core.Reference
	var methodSets []core.MethodSet
	relFiles := make([]string, 0, len(files))
	interfaces := make(map[string]bool)

	type parsedFile struct {
		rel    string
		src    []byte
		lang   *gotreesitter.Language
		tree   *gotreesitter.Tree
		ranges map[string]symbolRange
		starts []int
	}
	parsed := make([]parsedFile, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		lang := language()
		parser := gotreesitter.NewParser(lang)
		tree, err := parser.Parse(data)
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
		syms, ranges := extractSymbols(pkgPath, rel, data, facts, lang, starts, tree)
		for name := range interfaceNames(tree, lang, data) {
			interfaces[name] = true
		}
		symbols = append(symbols, syms...)
		methodSets = append(methodSets, extractMethodSets(pkgPath, facts, syms)...)
		relFiles = append(relFiles, rel)
		parsed = append(parsed, parsedFile{rel: rel, src: data, lang: lang, tree: tree, ranges: ranges, starts: starts})
	}

	for _, pf := range parsed {
		refs = append(refs, extractReferences(pkgPath, pf.rel, pf.src, pf.tree, pf.lang, symbols, pf.ranges, pf.starts, interfaces)...)
		pf.tree.Release()
	}

	// Storage requires unique symbol IDs within a package.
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

	summary := buildSummary(pkgPath, relFiles, symbols, false)
	return core.PackageIndex{
		PkgPath:    pkgPath,
		Symbols:    symbols,
		References: refs,
		MethodSets: msDedup,
		Summary:    summary,
	}
}
