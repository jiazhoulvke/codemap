// Package python implements a language plugin for Python using a pure-Go
// tree-sitter parser (gotreesitter) for symbols and candidate references.
package python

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

// Plugin is the Python language plugin.
type Plugin struct{}

func (p *Plugin) Name() string         { return "python" }
func (p *Plugin) Version() string      { return "0.1.0" }
func (p *Plugin) Extensions() []string { return append([]string(nil), codeExtensions...) }

// LooksLike reports whether root looks like a Python workspace.
//
// DetectLanguage orders plugins by name (php < python < typescript), so a
// mixed project that also has JS/TS or PHP manifests must be left to those
// plugins. Such projects can index Python with explicit --language python.
func (p *Plugin) LooksLike(root string) bool {
	for _, name := range []string{"pyproject.toml", "setup.py", "setup.cfg"} {
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && !st.IsDir() {
			// Defer to more established plugins in mixed repositories.
			for _, other := range []string{"go.mod", "composer.json", "package.json", "tsconfig.json", "jsconfig.json"} {
				if st, err := os.Stat(filepath.Join(root, other)); err == nil && !st.IsDir() {
					return false
				}
			}
			return true
		}
	}
	return false
}

// Test seams (package-level; not safe for parallel tests).
var (
	discoverProjectsForIndex  = discoverProjects
	discoverCodeFilesForIndex = discoverCodeFiles
)

// buildGroups discovers files, selects depth-limited dependencies and groups
// files into logical packages.
func buildGroups(req core.IndexRequest) (map[string][]string, map[string]bool, error) {
	configs, err := discoverProjectsForIndex(req.Root)
	if err != nil {
		return nil, nil, err
	}
	files, err := discoverCodeFilesForIndex(req.Root)
	if err != nil {
		return nil, nil, err
	}
	files = dedupStubFiles(files)

	depFiles := make(map[string]string)
	depImports := make(map[string]bool)
	if wantsIndexDeps(req) {
		if deps, err := discoverDeps(req.Root); err == nil {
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
		if depPkg := depFiles[f]; depPkg != "" {
			groups[depPkg] = append(groups[depPkg], f)
			continue
		}
		if isInSitePackages(f) {
			// Dependency file outside autoload-like source paths: skip.
			continue
		}
		cfg := configForFile(f, configs)
		if cfg == nil {
			fallback = append(fallback, f)
			continue
		}
		groups[packageID(relativeTo(req.Root, cfg.Path))] = append(groups[packageID(relativeTo(req.Root, cfg.Path))], f)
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
			case ".git", ".codemap", "dist", "build", "out", "__pycache__", ".mypy_cache", ".pytest_cache":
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
	summaryParts := make([]string, 0)
	relFiles := make([]string, 0, len(files))

	lang := language()
	program, err := newFactProgram(lang)
	if err != nil {
		return core.PackageIndex{PkgPath: pkgPath}
	}

	// Pass 1: symbols + method sets. Each file's AST is released immediately.
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		tree, err := gotreesitter.NewParser(lang).Parse(data)
		if err != nil || tree == nil {
			continue
		}
		facts := program.Extract(tree)
		rel := relativeTo(root, file)
		starts := lineStarts(data)
		syms, _ := extractSymbols(pkgPath, rel, data, facts, lang, starts, tree)
		symbols = append(symbols, syms...)
		methodSets = append(methodSets, extractMethodSets(pkgPath, facts, syms)...)
		// Include signature text so changing a function signature changes ExportHash.
		for _, s := range facts.Signatures {
			summaryParts = append(summaryParts, strings.Clone(s.Name+" "+s.Kind+" "+signatureText(s)))
		}
		for _, d := range facts.Declarations {
			if d.Container == "" {
				summaryParts = append(summaryParts, strings.Clone(d.Name+" "+d.Kind+" "+d.Shape))
			}
		}
		relFiles = append(relFiles, rel)
		tree.Release()
	}

	// Dependency packages only need symbols; workspace packages get refs too.
	if !strings.HasPrefix(pkgPath, "dep:") {
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			tree, err := gotreesitter.NewParser(lang).Parse(data)
			if err != nil || tree == nil {
				continue
			}
			facts := program.Extract(tree)
			rel := relativeTo(root, file)
			starts := lineStarts(data)
			_, ranges := extractSymbols(pkgPath, rel, data, facts, lang, starts, tree)
			refs = append(refs, extractReferences(pkgPath, rel, data, tree, lang, symbols, ranges, starts)...)
			tree.Release()
		}
	}

	seen := make(map[string]bool, len(symbols))
	dedup := make([]core.Symbol, 0, len(symbols))
	for _, s := range symbols {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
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
	if !strings.HasPrefix(pkgPath, "dep:") {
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
