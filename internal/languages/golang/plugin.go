// Package golang implements the first LanguagePlugin: Go.
// It converts go/packages + go/types results into the language-neutral model.
package golang

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

func init() {
	if err := core.Register(&Plugin{}); err != nil {
		panic(err)
	}
}

// Plugin is the Go language plugin.
type Plugin struct {
	mu          sync.Mutex
	streamCache *streamCache // set by StreamIndexPaths, consumed by StreamIndex
}

func (p *Plugin) Name() string         { return "go" }
func (p *Plugin) Version() string      { return "0.1.0" }
func (p *Plugin) Extensions() []string { return []string{".go"} }

// LooksLike reports whether root looks like a Go workspace.
func (p *Plugin) LooksLike(root string) bool {
	for _, name := range []string{"go.mod", "go.work"} {
		if st, err := os.Stat(filepath.Join(root, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// Index analyses the requested packages and returns language-neutral indexes.
// Test seams: replaced in tests to verify --jobs controls real parallelism.
// These are package-level globals and are NOT safe for parallel tests: any
// test that swaps them must not call t.Parallel().
var loadPackagesForIndex = loadPackages
var extractPackage = defaultExtractPackage

func defaultExtractPackage(pkg *packages.Package, root string) core.PackageIndex {
	symbols, objectIDs := extractSymbols(pkg, root)
	refs := extractReferences(pkg, root, objectIDs)
	methodSets := extractMethodSets(pkg)
	summary := buildSummary(pkg, root)
	return core.PackageIndex{
		PkgPath:    pkg.PkgPath,
		Symbols:    symbols,
		References: refs,
		MethodSets: methodSets,
		Summary:    summary,
	}
}

// buildTargets loads packages and returns the BFS-ordered extraction targets
// plus the set of workspace package paths (for External marking).
func buildTargets(ctx context.Context, req core.IndexRequest) ([]*packages.Package, map[string]bool, error) {
	pkgs, err := loadPackagesForIndex(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	workspacePkgs := make(map[string]bool, len(pkgs))
	for _, pkg := range pkgs {
		if pkg != nil && pkg.Types != nil {
			workspacePkgs[pkg.PkgPath] = true
		}
	}
	targets := make([]*packages.Package, 0, len(pkgs))
	if wantsIndexDeps(req) {
		seen := make(map[string]bool, len(pkgs))
		type item struct {
			pkg   *packages.Package
			depth int
		}
		queue := make([]item, 0, len(pkgs))
		limit := depDepthLimit(req)
		enqueue := func(q *packages.Package, d int) {
			if q == nil || seen[q.PkgPath] {
				return
			}
			seen[q.PkgPath] = true
			queue = append(queue, item{pkg: q, depth: d})
		}
		for _, pkg := range pkgs {
			enqueue(pkg, 0)
		}
		for len(queue) > 0 {
			it := queue[0]
			queue = queue[1:]
			q := it.pkg
			if it.depth < limit {
				for _, imp := range q.Imports {
					enqueue(imp, it.depth+1)
				}
			}
			if q.Types == nil {
				continue
			}
			targets = append(targets, q)
		}
	} else {
		for _, pkg := range pkgs {
			if pkg != nil && pkg.Types != nil {
				targets = append(targets, pkg)
			}
		}
	}
	return targets, workspacePkgs, nil
}

func (p *Plugin) Index(ctx context.Context, req core.IndexRequest) (core.IndexResult, error) {
	targets, workspacePkgs, err := buildTargets(ctx, req)
	if err != nil {
		return core.IndexResult{}, err
	}
	workers := workerCount(parseJobs(req), len(targets))
	slots := make([]core.PackageIndex, len(targets))
	work := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				index := extractPackage(targets[i], req.Root)
				if !workspacePkgs[targets[i].PkgPath] {
					index.External = true
				}
				slots[i] = index
			}
		}()
	}
	for i := range targets {
		work <- i
	}
	close(work)
	wg.Wait()
	return core.IndexResult{Packages: slots}, nil
}

// streamCacheKey carries buildTargets results between StreamIndexPaths and
// StreamIndex within one indexing run, avoiding a second expensive packages.Load.
type streamCache struct {
	targets       []*packages.Package
	workspacePkgs map[string]bool
}

// StreamIndexPaths returns package paths without extracting symbols and
// caches the loaded targets for the following StreamIndex call.
func (p *Plugin) StreamIndexPaths(ctx context.Context, req core.IndexRequest) ([]string, error) {
	targets, workspacePkgs, err := buildTargets(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		out = append(out, t.PkgPath)
	}
	p.mu.Lock()
	p.streamCache = &streamCache{targets: targets, workspacePkgs: workspacePkgs}
	p.mu.Unlock()
	return out, nil
}

// StreamIndex emits one package at a time for immediate persistence.
func (p *Plugin) StreamIndex(ctx context.Context, req core.IndexRequest, emit func(core.PackageIndex) error) error {
	var targets []*packages.Package
	var workspacePkgs map[string]bool
	p.mu.Lock()
	cached := p.streamCache
	p.streamCache = nil
	p.mu.Unlock()
	if cached != nil {
		targets, workspacePkgs = cached.targets, cached.workspacePkgs
	} else {
		var err error
		targets, workspacePkgs, err = buildTargets(ctx, req)
		if err != nil {
			return err
		}
	}
	workers := workerCount(parseJobs(req), len(targets))
	jobs := make(chan int)
	errs := make(chan error, 1)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				pkg := targets[i]
				index := extractPackage(pkg, req.Root)
				if !workspacePkgs[pkg.PkgPath] {
					index.External = true
				}
				// Drop this package's AST/TypesInfo as soon as it has been
				// extracted and emitted. Without this, the whole import graph
				// stays reachable for the entire run and GC cannot reclaim it.
				targets[i] = nil
				if err := emit(index); err != nil {
					select {
					case errs <- err:
					default:
					}
					return
				}
			}
		}()
	}
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	select {
	case err := <-errs:
		return err
	default:
		return nil
	}
}
