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
	found := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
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

// buildGroups discovers files, selects depth-limited dependencies, and groups
// files into logical packages (workspace tsconfig packages and dep:<name>).
func buildGroups(req core.IndexRequest) (map[string][]string, map[string]bool, error) {
	configs, err := discoverProjectsForIndex(req.Root)
	if err != nil {
		return nil, nil, err
	}
	files, err := discoverCodeFiles(req.Root, true)
	if err != nil {
		return nil, nil, err
	}

	// Dependency packages are discovered and depth-limited before grouping so
	// node_modules files beyond the limit never reach extraction.
	depDirToID := make(map[string]string)
	depImports := make(map[string]bool)
	if wantsIndexDeps(req) {
		depPackages, err := discoverDeps(req.Root)
		if err == nil {
			selected, reachable := selectDeps(req.Root, files, depPackages, depDepthLimit(req))
			for _, d := range selected {
				depDirToID[d.Dir] = d.ID
			}
			depImports = reachable
		}
	}

	// Keep workspace files plus files in selected dependency directories.
	kept := make([]string, 0, len(files))
	for _, f := range files {
		keep := !isInNodeModules(f)
		if !keep {
			for dir := range depDirToID {
				if strings.HasPrefix(f, dir+"/") {
					keep = true
					break
				}
			}
		}
		if keep {
			kept = append(kept, f)
		}
	}
	files = kept

	groups := make(map[string][]string)
	fallback := make([]string, 0)
	for _, f := range files {
		depPkg, bestDir := "", ""
		for dir, id := range depDirToID {
			if strings.HasPrefix(f, dir+"/") && len(dir) > len(bestDir) {
				depPkg, bestDir = id, dir
			}
		}
		if depPkg != "" {
			groups[depPkg] = append(groups[depPkg], f)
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

// Index indexes JS/TS projects, returning all packages at once. Prefer
// StreamIndex for large trees to keep memory bounded.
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
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				slots[i] = indexPackage(req.Root, paths[i], groups[paths[i]], wantsPrecise(req), depImports)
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

// StreamIndexPaths returns package paths without extracting any symbols.
func (p *Plugin) StreamIndexPaths(ctx context.Context, req core.IndexRequest) ([]string, error) {
	groups, _, err := buildGroups(req)
	if err != nil {
		return nil, err
	}
	return sortedPkgPaths(groups), nil
}

// StreamIndex emits one package at a time so the caller can persist and drop
// it immediately, keeping memory bounded for large dependency trees.
func (p *Plugin) StreamIndex(ctx context.Context, req core.IndexRequest, emit func(core.PackageIndex) error) error {
	groups, depImports, err := buildGroups(req)
	if err != nil {
		return err
	}
	for _, path := range sortedPkgPaths(groups) {
		pkg := indexPackage(req.Root, path, groups[path], wantsPrecise(req), depImports)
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

func discoverCodeFiles(root string, includeDeps bool) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "dist" || base == "build" || base == ".next" || base == "out" ||
				base == "coverage" || base == ".git" || base == ".codemap" {
				return filepath.SkipDir
			}
			if base == "node_modules" && !includeDeps {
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

func indexPackage(root, pkgPath string, files []string, precise bool, depImports map[string]bool) core.PackageIndex {
	sort.Strings(files)
	var symbols []core.Symbol
	var refs []core.Reference
	var methodSets []core.MethodSet
	summaryParts := make([]string, 0)
	relFiles := make([]string, 0, len(files))

	// Two passes without retaining file bytes or ASTs: Pass 1 collects every
	// symbol in the package; Pass 2 re-parses each file and resolves identifier
	// occurrences against the complete symbol set. Holding all file contents
	// and trees at once made a 20k-file dependency tree consume >6 GB.
	for _, file := range files {
		forEachSegment(root, file, func(rel string, seg segment, tree *gotreesitter.Tree, facts gotreesitter.FactSet) {
			if tree == nil {
				if seg.data != nil {
					relFiles = append(relFiles, rel) // SFC with no script
				}
				return
			}
			syms, _ := extractSymbols(pkgPath, rel, facts, seg.fullStarts, seg.offset)
			symbols = append(symbols, syms...)
			methodSets = append(methodSets, extractMethodSets(pkgPath, facts, syms)...)
			// Copy fact strings into Go heap; FactSet may point into the
			// tree-sitter arena which is released after this callback.
			for _, d := range facts.Declarations {
				if d.Container == "" {
					summaryParts = append(summaryParts, strings.Clone(d.Name+" "+d.Kind+" "+d.Shape))
				}
			}
			relFiles = append(relFiles, rel)
		})
	}
	// Dependency packages only need symbols for search/jump; building their
	// internal reference graph would double parse time and memory for tens of
	// thousands of files with little user value. Workspace packages keep the
	// full two-pass treatment.
	if !strings.HasPrefix(pkgPath, "dep:") {
		for _, file := range files {
			forEachSegment(root, file, func(rel string, seg segment, tree *gotreesitter.Tree, facts gotreesitter.FactSet) {
				if tree == nil || seg.data == nil {
					return
				}
				_, ranges := extractSymbols(pkgPath, rel, facts, seg.fullStarts, seg.offset)
				refs = append(refs, extractReferences(pkgPath, rel, seg.data, tree, seg.lang, symbols, ranges, seg.fullStarts, seg.offset)...)
			})
		}
	}
	if precise && len(refs) > 0 {
		if refined, err := refineReferences(root, pkgPath, files, refs, symbols); err == nil {
			refs = refined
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
	if strings.HasPrefix(pkgPath, "tsconfig") || pkgPath == "syntactic" {
		for id := range depImports {
			imports = append(imports, id)
		}
	}
	summary := buildSummary(pkgPath, relFiles, summaryParts, imports, false)
	return core.PackageIndex{
		PkgPath:    pkgPath,
		Symbols:    symbols,
		References: refs,
		MethodSets: msDedup,
		Summary:    summary,
	}
}

func wantsPrecise(req core.IndexRequest) bool {
	return strings.EqualFold(req.Config["precise"], "true")
}
