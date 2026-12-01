package golang

import (
	"context"
	"go/types"
	"strconv"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

// TestIndexDepsTraversesImportsOfUn-extractablePackages proves that a
// dependency with Types==nil (e.g. a package that failed to type-check) does
// not truncate the BFS: its imports must still be indexed.
// Not parallel: swaps the package-level load/extract test seams.
func TestIndexDepsTraversesImportsOfUnExtractablePackages(t *testing.T) {
	origLoad, origExtract := loadPackagesForIndex, extractPackage
	defer func() { loadPackagesForIndex, extractPackage = origLoad, origExtract }()

	// The workspace package imports "bad", which has no Types. "bad" imports
	// "deep", which is fully extractable. The old implementation stopped at
	// "bad" and silently dropped "deep".
	deep := &packages.Package{
		PkgPath: "example.com/deep",
		Types:   types.NewPackage("example.com/deep", "deep"),
	}
	bad := &packages.Package{
		PkgPath: "example.com/bad",
		Types:   nil,
		Imports: map[string]*packages.Package{"example.com/deep": deep},
	}
	workspace := &packages.Package{
		PkgPath: "example.com/workspace",
		Types:   types.NewPackage("example.com/workspace", "workspace"),
		Imports: map[string]*packages.Package{"example.com/bad": bad},
	}

	loadPackagesForIndex = func(context.Context, core.IndexRequest) ([]*packages.Package, error) {
		return []*packages.Package{workspace}, nil
	}
	extractPackage = func(pkg *packages.Package, root string) core.PackageIndex {
		return core.PackageIndex{PkgPath: pkg.PkgPath}
	}

	req := core.IndexRequest{
		Root: ".",
		Config: map[string]string{
			"index_deps": "true",
			"jobs":       "1",
		},
	}
	result, err := (&Plugin{}).Index(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		"example.com/workspace": true,
		"example.com/deep":      true,
	}
	if len(result.Packages) != len(want) {
		t.Fatalf("got %d packages, want %d: %+v", len(result.Packages), len(want), result.Packages)
	}
	for _, p := range result.Packages {
		if !want[p.PkgPath] {
			t.Errorf("unexpected package %q", p.PkgPath)
		}
		delete(want, p.PkgPath)
	}
	for p := range want {
		t.Errorf("package %q missing from result", p)
	}
}

// TestIndexDepsMarksExternalFlags proves workspace packages keep External=false
// while every dependency package is marked External=true.
// Not parallel: swaps the package-level load/extract test seams.
func TestIndexDepsMarksExternalFlags(t *testing.T) {
	origLoad, origExtract := loadPackagesForIndex, extractPackage
	defer func() { loadPackagesForIndex, extractPackage = origLoad, origExtract }()

	dep := &packages.Package{
		PkgPath: "example.com/dep",
		Types:   types.NewPackage("example.com/dep", "dep"),
	}
	workspace := &packages.Package{
		PkgPath: "example.com/workspace",
		Types:   types.NewPackage("example.com/workspace", "workspace"),
		Imports: map[string]*packages.Package{"example.com/dep": dep},
	}

	loadPackagesForIndex = func(context.Context, core.IndexRequest) ([]*packages.Package, error) {
		return []*packages.Package{workspace}, nil
	}
	extractPackage = func(pkg *packages.Package, root string) core.PackageIndex {
		return core.PackageIndex{PkgPath: pkg.PkgPath}
	}

	req := core.IndexRequest{
		Root:   ".",
		Config: map[string]string{"index_deps": "true", "jobs": "1"},
	}
	result, err := (&Plugin{}).Index(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range result.Packages {
		got[p.PkgPath] = p.External
	}
	if got["example.com/workspace"] {
		t.Error("workspace package must not be External")
	}
	if !got["example.com/dep"] {
		t.Error("dependency package must be External")
	}
}

// TestIndexDepsDepthLimit proves packages beyond dep_depth are not indexed,
// and that a package at the exact limit is still included.
func TestIndexDepsDepthLimit(t *testing.T) {
	origLoad, origExtract := loadPackagesForIndex, extractPackage
	defer func() { loadPackagesForIndex, extractPackage = origLoad, origExtract }()

	// workspace -> a(depth1) -> b(depth2) -> c(depth3)
	c := &packages.Package{PkgPath: "example.com/c", Types: types.NewPackage("example.com/c", "c")}
	b := &packages.Package{PkgPath: "example.com/b", Types: types.NewPackage("example.com/b", "b"), Imports: map[string]*packages.Package{"example.com/c": c}}
	a := &packages.Package{PkgPath: "example.com/a", Types: types.NewPackage("example.com/a", "a"), Imports: map[string]*packages.Package{"example.com/b": b}}
	ws := &packages.Package{PkgPath: "example.com/ws", Types: types.NewPackage("example.com/ws", "ws"), Imports: map[string]*packages.Package{"example.com/a": a}}

	loadPackagesForIndex = func(context.Context, core.IndexRequest) ([]*packages.Package, error) {
		return []*packages.Package{ws}, nil
	}
	extractPackage = func(pkg *packages.Package, root string) core.PackageIndex {
		return core.PackageIndex{PkgPath: pkg.PkgPath}
	}

	for _, tc := range []struct {
		limit int
		want  map[string]bool
	}{
		{2, map[string]bool{"example.com/ws": true, "example.com/a": true, "example.com/b": true}},
		{1, map[string]bool{"example.com/ws": true, "example.com/a": true}},
		{0, map[string]bool{"example.com/ws": true}},
	} {
		req := core.IndexRequest{Root: ".", Config: map[string]string{
			"index_deps": "true", "dep_depth": strconv.Itoa(tc.limit), "jobs": "1",
		}}
		result, err := (&Plugin{}).Index(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, p := range result.Packages {
			got[p.PkgPath] = true
		}
		if len(got) != len(tc.want) {
			t.Fatalf("limit=%d got %v, want %v", tc.limit, got, tc.want)
		}
		for k := range tc.want {
			if !got[k] {
				t.Errorf("limit=%d missing %q", tc.limit, k)
			}
		}
	}
}
