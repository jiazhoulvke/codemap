package php

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// TestPHPDepsDepthLimit builds a synthetic vendor tree:
//
//	workspace --(use Vendor\A\...)--> a --(use Vendor\B\...)--> b
//
// and verifies depth limiting plus autoload filtering.
func TestPHPDepsDepthLimit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "composer.json", `{"name":"root/root"}`)
	writeFile(t, root, "src/index.php", `<?php
namespace App;
use Vendor\A\Service;
`)

	mkPkg := func(name, autoload, src string) {
		dir := filepath.Join(root, "vendor", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "composer.json", `{"name":"`+name+`","autoload":`+autoload+`}`)
		writeFile(t, dir, "src/Service.php", src)
		// autoload-dev file must never be indexed.
		writeFile(t, dir, "tests/Ignored.php", `<?php namespace Vendor\Ignored; class Ignored {}`)
	}
	mkPkg("vendor/a", `{"psr-4":{"Vendor\\A\\":"src/"}}`, `<?php
namespace Vendor\A;
use Vendor\B\Service;
class Service {}
`)
	mkPkg("vendor/b", `{"psr-4":{"Vendor\\B\\":"src/"}}`, `<?php namespace Vendor\B; class Service {}`)

	for _, tc := range []struct {
		limit int
		want  map[string]bool
	}{
		{1, map[string]bool{"composer": true, "vendor:vendor/a": true}},
		{2, map[string]bool{"composer": true, "vendor:vendor/a": true, "vendor:vendor/b": true}},
	} {
		res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
			Root:   root,
			Config: map[string]string{"jobs": "1", "index_deps": "true", "dep_depth": strconv.Itoa(tc.limit)},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[string]bool)
		for _, p := range res.Packages {
			got[p.PkgPath] = true
		}
		if len(got) != len(tc.want) {
			t.Fatalf("limit=%d packages=%v, want %v", tc.limit, got, tc.want)
		}
		for k := range tc.want {
			if !got[k] {
				t.Errorf("limit=%d missing %q", tc.limit, k)
			}
		}
	}

	// autoload-dev tests must not appear as symbols.
	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root:   root,
		Config: map[string]string{"jobs": "1", "index_deps": "true", "dep_depth": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Packages {
		for _, s := range p.Symbols {
			if s.Name == "Ignored" {
				t.Fatal("autoload-dev test file was indexed")
			}
		}
	}
}

func TestPHPNoIndexDeps(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "composer.json", `{"name":"root/root"}`)
	writeFile(t, root, "index.php", `<?php use Vendor\A\X;`)
	pkgDir := filepath.Join(root, "vendor", "vendor", "a")
	writeFile(t, pkgDir, "composer.json", `{"name":"vendor/a","autoload":{"psr-4":{"Vendor\\A\\":"src/"}}}`)
	writeFile(t, pkgDir, "src/X.php", `<?php namespace Vendor\A; class X {}`)

	res, err := (&Plugin{}).Index(context.Background(), core.IndexRequest{
		Root:   root,
		Config: map[string]string{"jobs": "1", "index_deps": "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 || res.Packages[0].PkgPath != "composer" {
		t.Fatalf("--no-index-deps packages = %v", res.Packages)
	}
}
