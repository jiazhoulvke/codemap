package golang

import (
	"context"
	"go/types"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

// TestJobsControlsConcurrency proves --jobs governs real parallelism in the
// extraction phase: jobs=1 yields peak 1, jobs=3 reaches peak 3, and results
// remain in deterministic input order regardless of completion order.
// Not parallel: swaps the package-level load/extract test seams.
func TestJobsControlsConcurrency(t *testing.T) {
	origLoad, origExtract := loadPackagesForIndex, extractPackage
	defer func() { loadPackagesForIndex, extractPackage = origLoad, origExtract }()

	for _, tc := range []struct {
		jobs     int
		wantPeak int32
	}{
		{1, 1},
		{3, 3},
	} {
		func() {
			var cur, peak int32
			var mu sync.Mutex
			release := make(chan struct{})
			extractPackage = func(pkg *packages.Package, root string) core.PackageIndex {
				n := atomic.AddInt32(&cur, 1)
				mu.Lock()
				if n > peak {
					peak = n
				}
				mu.Unlock()
				<-release // hold until expected workers are concurrently inside
				atomic.AddInt32(&cur, -1)
				return core.PackageIndex{PkgPath: pkg.PkgPath}
			}

			pkgs := make([]*packages.Package, 12)
			for i := range pkgs {
				pkgs[i] = &packages.Package{
					PkgPath: "example.com/p" + strconv.Itoa(i),
					Types:   types.NewPackage("example.com/p"+strconv.Itoa(i), "p"),
				}
			}
			loadPackagesForIndex = func(context.Context, core.IndexRequest) ([]*packages.Package, error) {
				return pkgs, nil
			}

			req := core.IndexRequest{Root: fixtureRoot(t), Config: map[string]string{"jobs": strconv.Itoa(tc.jobs)}}
			var result core.IndexResult
			done := make(chan struct{})
			go func() {
				result, _ = (&Plugin{}).Index(context.Background(), req)
				close(done)
			}()

			deadline := time.After(2 * time.Second)
			for atomic.LoadInt32(&cur) < tc.wantPeak {
				select {
				case <-deadline:
					t.Fatalf("jobs=%d: peak concurrency %d, want %d", tc.jobs, atomic.LoadInt32(&cur), tc.wantPeak)
				default:
					time.Sleep(time.Millisecond)
				}
			}
			close(release)
			<-done

			mu.Lock()
			gotPeak := peak
			mu.Unlock()
			if gotPeak != tc.wantPeak {
				t.Fatalf("jobs=%d: peak concurrency = %d, want %d", tc.jobs, gotPeak, tc.wantPeak)
			}
			// Deterministic order: slots must follow input order.
			if len(result.Packages) != len(pkgs) {
				t.Fatalf("jobs=%d: got %d packages, want %d", tc.jobs, len(result.Packages), len(pkgs))
			}
			for i, pi := range result.Packages {
				if pi.PkgPath != pkgs[i].PkgPath {
					t.Fatalf("jobs=%d: result[%d]=%q, want %q", tc.jobs, i, pi.PkgPath, pkgs[i].PkgPath)
				}
			}
		}()
	}
}
