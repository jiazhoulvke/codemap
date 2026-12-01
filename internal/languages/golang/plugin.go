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
type Plugin struct{}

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

func (p *Plugin) Index(ctx context.Context, req core.IndexRequest) (core.IndexResult, error) {
	pkgs, err := loadPackagesForIndex(ctx, req)
	if err != nil {
		return core.IndexResult{}, err
	}
	result := core.IndexResult{}
	// A PkgPath must appear exactly once: storage.WritePackages deletes a
	// package's data before writing, so duplicates would clobber each other.
	workspacePkgs := make(map[string]bool, len(pkgs))
	for _, pkg := range pkgs {
		if pkg != nil && pkg.Types != nil {
			workspacePkgs[pkg.PkgPath] = true
		}
	}

	targets := make([]*packages.Package, 0, len(pkgs))
	if wantsIndexDeps(req) {
		// Walk the full dependency closure (standard library + third-party
		// modules). NeedDeps in loadMode() makes Syntax/TypesInfo available for
		// every package, so dependencies are indexed exactly like workspace
		// packages. Workspace packages come first; the BFS order is stable.
		//
		// Traversal and extraction are deliberately separate: a package with
		// Types==nil cannot be extracted, but its imports must still be walked
		// so their transitive dependencies are not silently dropped. A single
		// `seen` map keyed by PkgPath guards both operations.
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
			enqueue(pkg, 0) // workspace packages are depth 0
		}
		for len(queue) > 0 {
			it := queue[0]
			queue = queue[1:]
			q := it.pkg
			// Imports are enqueued even when q itself cannot be extracted.
			// Packages deeper than the configured limit are not indexed and
			// their imports are not traversed.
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

	// --jobs governs parallel extraction. Each worker writes to its own slot,
	// preserving deterministic order regardless of completion order.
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
	result.Packages = append(result.Packages, slots...)
	return result, nil
}
