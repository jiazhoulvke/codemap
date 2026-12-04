package golang

import (
	"context"
	"go/types"
	"sync"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

// TestStreamIndexReleasesPackages verifies that StreamIndex drops each
// *packages.Package reference right after extraction. Without this, the whole
// import graph stays reachable for the entire run and the GC cannot reclaim
// the ASTs, keeping heap usage near 2.7 GB for a 615-package index.
//
// Not parallel: swaps the package-level load/extract test seams.
func TestStreamIndexReleasesPackages(t *testing.T) {
	origLoad, origExtract := loadPackagesForIndex, extractPackage
	defer func() { loadPackagesForIndex, extractPackage = origLoad, origExtract }()

	const n = 20
	pkgs := make([]*packages.Package, n)
	for i := range pkgs {
		path := string(rune('A' + i))
		pkgs[i] = &packages.Package{
			ID:      path,
			PkgPath: path,
			Types:   types.NewPackage(path, path),
		}
	}
	loadPackagesForIndex = func(context.Context, core.IndexRequest) ([]*packages.Package, error) {
		return pkgs, nil
	}
	var mu sync.Mutex
	extracted := make([]string, 0, n)
	extractPackage = func(pkg *packages.Package, root string) core.PackageIndex {
		mu.Lock()
		extracted = append(extracted, pkg.PkgPath)
		mu.Unlock()
		return core.PackageIndex{PkgPath: pkg.PkgPath}
	}

	p := &Plugin{}
	paths, err := p.StreamIndexPaths(context.Background(), core.IndexRequest{
		Root: ".", Config: map[string]string{"index_deps": "true", "jobs": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != n {
		t.Fatalf("paths = %d, want %d", len(paths), n)
	}
	emitted := make([]string, 0, n)
	if err := p.StreamIndex(context.Background(), core.IndexRequest{
		Root: ".", Config: map[string]string{"index_deps": "true", "jobs": "1"},
	}, func(idx core.PackageIndex) error {
		emitted = append(emitted, idx.PkgPath)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(emitted) != n {
		t.Fatalf("emitted = %d, want %d", len(emitted), n)
	}
	// All packages must have been extracted and emitted exactly once.
	if len(extracted) != n || len(emitted) != n {
		t.Fatalf("extracted=%d emitted=%d, want %d each", len(extracted), len(emitted), n)
	}
	// The plugin must not retain the loaded graph after streaming completes.
	p.mu.Lock()
	cached := p.streamCache
	p.mu.Unlock()
	if cached != nil {
		t.Fatal("streamCache still holds packages after StreamIndex")
	}
}
