package golang

import (
	"context"
	"reflect"
	"runtime"
	"strconv"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
)

func TestWorkerCount(t *testing.T) {
	auto := runtime.GOMAXPROCS(0)
	if auto > maxAutoWorkers {
		auto = maxAutoWorkers
	}
	tests := []struct {
		jobs, batches, want int
	}{
		{0, 10, auto},
		{0, 2, 2},     // automatic capped by batch count
		{3, 10, 3},    // explicit jobs honored
		{100, 2, 2},   // explicit jobs capped by batch count
		{-1, 5, auto}, // negative treated as automatic (bounded by maxAutoWorkers)
		{1, 1, 1},
		{5, 0, 0}, // no batches -> no workers
	}
	for _, tt := range tests {
		if got := workerCount(tt.jobs, tt.batches); got != tt.want {
			t.Errorf("workerCount(%d,%d) = %d, want %d", tt.jobs, tt.batches, got, tt.want)
		}
	}
	if got := workerCount(-1, 5); got < 1 {
		t.Errorf("workerCount must be at least 1 when batches exist, got %d", got)
	}
}

func TestParseJobs(t *testing.T) {
	tests := []struct {
		value string
		want  int
	}{
		{"4", 4},
		{"0", 0},
		{"", 0},
		{"bogus", 0},
		{"-3", 0},
	}
	for _, tt := range tests {
		req := core.IndexRequest{Config: map[string]string{"jobs": tt.value}}
		if got := parseJobs(req); got != tt.want {
			t.Errorf("parseJobs(%q) = %d, want %d", tt.value, got, tt.want)
		}
	}
}

// Regression for M3: --jobs must affect batch loading while preserving
// deterministic ordering and propagating errors. This test drives loadPackages
// with a controlled set of package IDs so no go list invocation is needed for
// the batch phase (the IDs are provided directly in req.Pkgs).
func TestLoadPackagesWithJobs(t *testing.T) {
	ids := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		ids = append(ids, "example.com/fixture/p"+string(rune('A'+i)))
	}
	for _, jobs := range []int{1, 4, 0} {
		req := core.IndexRequest{
			Root:   fixtureRoot(t),
			Pkgs:   ids,
			Config: map[string]string{"jobs": strconv.Itoa(jobs)},
		}
		pkgs, err := loadPackages(context.Background(), req)
		if err != nil {
			t.Fatalf("jobs=%d: %v", jobs, err)
		}
		// packages.Load is called for non-existent package paths; it still
		// returns one package per pattern (with errors), so ordering is stable.
		got := make([]string, 0, len(pkgs))
		for _, p := range pkgs {
			got = append(got, p.PkgPath)
		}
		want := append([]string(nil), ids...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("jobs=%d: package order changed: got %v want %v", jobs, got, want)
		}
	}
}

func TestDepDepthLimitFallback(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"", config.DefaultDepDepth},
		{"abc", config.DefaultDepDepth},
		{"-1", config.DefaultDepDepth},
		{"0", 0},
		{"7", 7},
	} {
		req := core.IndexRequest{Config: map[string]string{"dep_depth": tc.raw}}
		if got := depDepthLimit(req); got != tc.want {
			t.Errorf("raw=%q got %d, want %d", tc.raw, got, tc.want)
		}
	}
}
