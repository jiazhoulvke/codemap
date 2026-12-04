package incremental

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/jiazhoulvke/codemap/internal/languages/php"
	_ "github.com/jiazhoulvke/codemap/internal/languages/python"
	_ "github.com/jiazhoulvke/codemap/internal/languages/typescript"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func hashBytes(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func newTestTree(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "i.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := storage.SetMeta(db, "index_started_at", "0"); err != nil {
		t.Fatal(err)
	}
	return db, dir
}

func addFile(t *testing.T, db *sql.DB, dir, rel, content, pkg string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(
		`INSERT INTO files(path,size,mtime_ns,content_hash,language,pkg_path,indexed_at) VALUES(?,?,?,?,?,?,?) `+
			`ON CONFLICT(path) DO UPDATE SET size=excluded.size,mtime_ns=excluded.mtime_ns,content_hash=excluded.content_hash`,
		rel, info.Size(), info.ModTime().UnixNano(), hashBytes([]byte(content)), "go", pkg, 1,
	)
	if err != nil {
		t.Fatal(err)
	}
}

func changeKind(changes []Change, path string) (string, bool) {
	for _, c := range changes {
		if c.Path == path {
			return c.Kind, true
		}
	}
	return "", false
}

func TestDetectorNewModifiedDeletedAndTouch(t *testing.T) {
	db, dir := newTestTree(t)
	addFile(t, db, dir, "a.go", "package a\n", "example.com/a")
	d := New(dir, db)

	changes, err := d.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Fatalf("initial scan should be clean: %v", changes)
	}

	// A brand new file is detected.
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, _ = d.Scan()
	if kind, ok := changeKind(changes, "b.go"); !ok || kind != "new" {
		t.Fatalf("new file not detected: %v", changes)
	}

	// Register b.go in files so later scans treat it as known.
	addFile(t, db, dir, "b.go", "package b\n", "example.com/b")

	// Content change is detected; a touch (mtime only) is swallowed by hash.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, _ = d.Scan()
	if kind, ok := changeKind(changes, "a.go"); !ok || kind != "modified" {
		t.Fatalf("modified file not detected: %v", changes)
	}
	addFile(t, db, dir, "a.go", "package a\n// changed\n", "example.com/a")
	changes, _ = d.Scan()
	if len(changes) != 0 {
		t.Fatalf("after re-registering content, scan should be clean: %v", changes)
	}

	// Deleting a file yields a deleted change.
	if err := os.Remove(filepath.Join(dir, "b.go")); err != nil {
		t.Fatal(err)
	}
	changes, _ = d.Scan()
	if kind, ok := changeKind(changes, "b.go"); !ok || kind != "deleted" {
		t.Fatalf("deleted file not detected: %v", changes)
	}
}

func TestDetectorExcludesDirectories(t *testing.T) {
	db, dir := newTestTree(t)
	addFile(t, db, dir, "keep.go", "package keep\n", "example.com/keep")
	for _, excluded := range []string{".git/config", ".worktrees/feat/x.go", "vendor/v.go", "testdata/t.go", "_hidden/h.go"} {
		full := filepath.Join(dir, filepath.FromSlash(excluded))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte("x"), 0o644)
	}
	changes, err := New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		for _, prefix := range []string{".git/", ".worktrees/", "testdata/", "_hidden/"} {
			if len(c.Path) >= len(prefix) && c.Path[:len(prefix)] == prefix {
				t.Fatalf("excluded path appeared in changes: %v", c)
			}
		}
	}
}

func TestIsOutOfWorkspace(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"pkg/file.go", false},
		{"sub/pkg/file.go", false},
		{"../other/file.go", true},
		{"../../go/src/fmt/print.go", true},
		{"C:/go/src/fmt/print.go", true},
		{"d:/go/pkg/mod/x@v1/file.go", true},
		{"//server/share/pkg/file.go", true},
		{"/usr/local/go/src/fmt/print.go", true},
	}
	for _, tc := range tests {
		if got := isOutOfWorkspace(tc.path); got != tc.want {
			t.Errorf("isOutOfWorkspace(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestLocalReplaceHashChangesWithTargetSource(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "localmod")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	gomod := "module example.com/main\n\ngo 1.27\n\nrequire example.com/local v0.0.0\n\nreplace example.com/local => ./localmod\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(target, "x.go")
	if err := os.WriteFile(src, []byte("package local\nfunc A(){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := localReplaceHash(root)
	if err != nil || before == "" {
		t.Fatalf("localReplaceHash = %q, %v", before, err)
	}
	// Editing the replaced module must change the hash.
	if err := os.WriteFile(src, []byte("package local\nfunc B(){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := localReplaceHash(root)
	if err != nil || after == "" {
		t.Fatalf("localReplaceHash = %q, %v", after, err)
	}
	if before == after {
		t.Fatal("editing a local replace target did not change its hash")
	}
}

func TestLocalReplaceHashIgnoresVersionedReplaces(t *testing.T) {
	root := t.TempDir()
	gomod := "module example.com/main\n\ngo 1.27\n\nreplace example.com/x => example.com/x v1.2.3\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := localReplaceHash(root)
	if err != nil || got != "" {
		t.Fatalf("versioned replace: got %q, %v; want empty", got, err)
	}
}

func TestScanDetectsDeletedLocalReplaceTarget(t *testing.T) {
	db, dir := newTestTree(t)
	// go.mod declares a local replace target.
	gomod := "module example.com/main\n\ngo 1.27\n\nreplace example.com/local => ./localmod\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "localmod")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "x.go"), []byte("package local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Record the manifest as if a full index just completed (including the
	// replace-target hash and the go.mod hash so the go.mod branch is quiet).
	storedHash, err := localReplaceHash(dir)
	if err != nil || storedHash == "" {
		t.Fatalf("localReplaceHash = %q, %v", storedHash, err)
	}
	if err := storage.SetMeta(db, "manifest_local_replaces", storedHash); err != nil {
		t.Fatal(err)
	}
	gm := sha256.Sum256([]byte(gomod))
	if err := storage.SetMeta(db, "manifest_go.mod", hex.EncodeToString(gm[:])); err != nil {
		t.Fatal(err)
	}

	// Deleting the target directory leaves go.mod unchanged but removes all
	// its source; the detector must still report a manifest change.
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	changes, err := New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range changes {
		if c.Path == "go.mod" {
			found = true
		}
	}
	if !found {
		t.Fatalf("deleting a local replace target did not trigger a go.mod change: %+v", changes)
	}
}

func TestLocalReplaceHashIgnoresCommentsAndParsesBlock(t *testing.T) {
	root := t.TempDir()
	// A commented-out replace must be ignored; a block replace must be honored.
	gomod := "module example.com/main\n\ngo 1.27\n\n" +
		"// replace example.com/ignored => ./ignored\n\n" +
		"replace (\n\texample.com/local => ./localmod\n)\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "localmod")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "x.go"), []byte("package local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := localReplaceHash(root)
	if err != nil || got == "" {
		t.Fatalf("block replace not parsed: hash=%q err=%v", got, err)
	}
	// Now remove the real replace line but keep the comment; hash must vanish.
	gomod2 := "module example.com/main\n\ngo 1.27\n\n// replace example.com/local => ./localmod\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod2), 0o644); err != nil {
		t.Fatal(err)
	}
	got2, err := localReplaceHash(root)
	if err != nil || got2 != "" {
		t.Fatalf("commented replace should be ignored: hash=%q err=%v", got2, err)
	}
}

func TestLocalReplaceHashCached(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "localmod")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module m\nreplace x => ./localmod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(target, "x.go")
	if err := os.WriteFile(src, []byte("package local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := map[string]string{}
	get := func(k string) (string, error) { return meta[k], nil }

	// First call: no stored values -> compute fresh.
	h1, fp1, err := localReplaceHashCached(root, get)
	if err != nil || h1 == "" || fp1 == "" {
		t.Fatalf("first call: h=%q fp=%q err=%v", h1, fp1, err)
	}
	meta["manifest_local_replaces"] = h1
	meta["manifest_local_replaces_fp"] = fp1

	// Second call with unchanged files: fingerprint matches -> cached hash.
	h2, fp2, err := localReplaceHashCached(root, get)
	if err != nil || h2 != h1 || fp2 != fp1 {
		t.Fatalf("cached call: h=%q fp=%q err=%v; want h=%q fp=%q", h2, fp2, err, h1, fp1)
	}

	// Changing a file changes both fingerprint and hash.
	if err := os.WriteFile(src, []byte("package local\nfunc A(){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h3, fp3, err := localReplaceHashCached(root, get)
	if err != nil || h3 == h1 || fp3 == fp1 {
		t.Fatalf("changed call: h=%q fp=%q err=%v", h3, fp3, err)
	}
}

func TestDetectorSkipsTestAndBuildTaggedFiles(t *testing.T) {
	db, dir := newTestTree(t)
	// A normal file indexed in the DB.
	addFile(t, db, dir, "keep.go", "package p\n", "example.com/p")
	// Test file and build-tagged file present on disk but not in the DB
	// (packages.Load with Tests:false never records them).
	if err := os.WriteFile(filepath.Join(dir, "keep_test.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tagged := filepath.Join(dir, "tagged.go")
	if err := os.WriteFile(tagged, []byte("//go:build special\n\npackage p\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Path == "keep_test.go" || c.Path == "tagged.go" {
			t.Errorf("non-indexable file %q reported as %s", c.Path, c.Kind)
		}
	}
	if len(changes) != 0 {
		t.Fatalf("expected no changes, got %+v", changes)
	}
}

func TestDetectorVueFiles(t *testing.T) {
	db, dir := newTestTree(t)
	defer db.Close()

	// A new .vue file must be reported; a .spec.vue file must be ignored.
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("widget.vue", `<template><div/></template>`)
	write("widget.spec.vue", `<template><div/></template>`)

	changes, err := New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	kind, ok := changeKind(changes, "widget.vue")
	if !ok || kind != "new" {
		t.Fatalf("widget.vue change = (%q,%t), want (new,true)", kind, ok)
	}
	if _, ok := changeKind(changes, "widget.spec.vue"); ok {
		t.Fatal(".spec.vue must be excluded from incremental detection")
	}
}

func TestDetectorPHPFiles(t *testing.T) {
	db, dir := newTestTree(t)
	defer db.Close()
	// Seed the manifest hash so composer.json changes are compared, not skipped.
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"name":"a"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := storage.SetMeta(db, "manifest_composer.json", hashBytes([]byte(`{"name":"a"}`))); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(dir, filepath.FromSlash("src/foo.php"))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(`<?php function f(){}`), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err := New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if kind, ok := changeKind(changes, "src/foo.php"); !ok || kind != "new" {
		t.Fatalf("php change = (%q,%t), want (new,true)", kind, ok)
	}
	// A composer.json edit must surface as a manifest change (full rebuild).
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"name":"b"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err = New(dir, db).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if !IsManifestChange(changes) {
		t.Fatalf("composer.json change not detected: %v", changes)
	}
}
