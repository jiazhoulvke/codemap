package analyze_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func snapshotIndexedAt(t *testing.T, dbPath string) map[string]int64 {
	t.Helper()
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := make(map[string]int64)
	rows, err := db.Query(`SELECT pkg_path,indexed_at FROM packages`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var pkg string
		var at int64
		if err := rows.Scan(&pkg, &at); err != nil {
			t.Fatal(err)
		}
		out[pkg] = at
	}
	return out
}

func countReindexed(before, after map[string]int64) int {
	n := 0
	for pkg, at := range after {
		if at > before[pkg] {
			n++
		}
	}
	return n
}

func replaceInFile(t *testing.T, path, old, new string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, old) {
		t.Fatalf("text %q not found in %s", old, path)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(text, old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIncrementalScenarios(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	ctx := context.Background()

	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	before := snapshotIndexedAt(t, dbPath)
	if len(before) != 31 {
		t.Fatalf("initial packages = %d, want 31", len(before))
	}

	// 1) Function-body edit: export hash unchanged -> only p00 reindexed.
	replaceInFile(t, filepath.Join(root, "p00", "types.go"), "return 42", "return 43")
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	after := snapshotIndexedAt(t, dbPath)
	if n := countReindexed(before, after); n != 1 {
		t.Fatalf("body edit reindexed %d packages, want 1", n)
	}
	before = after

	// 2) Exported signature edit: export hash changes -> importer p01 reindexed.
	replaceInFile(t, filepath.Join(root, "p00", "types.go"), "func New(name string) Impl", "func New(name string, extra int) Impl")
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	after = snapshotIndexedAt(t, dbPath)
	if n := countReindexed(before, after); n < 2 {
		t.Fatalf("signature edit reindexed %d packages, want at least 2", n)
	}
	before = after

	// 3) Touch without content change -> no reindex.
	path := filepath.Join(root, "p00", "types.go")
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	after = snapshotIndexedAt(t, dbPath)
	if n := countReindexed(before, after); n != 0 {
		t.Fatalf("touch reindexed %d packages, want 0", n)
	}
	before = after

	// 4) Deleted file -> package removed.
	if err := os.Remove(filepath.Join(root, "p29", "type.go")); err != nil {
		t.Fatal(err)
	}
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM packages WHERE pkg_path='example.com/fixture/p29'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if count != 0 {
		t.Fatalf("deleted package still present: %d", count)
	}

	// 5) go.mod change -> full rebuild and ghost reconciliation.
	before = snapshotIndexedAt(t, dbPath)
	replaceInFile(t, filepath.Join(root, "go.mod"), "go 1.27", "go 1.27\n// manifest changed")
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	after = snapshotIndexedAt(t, dbPath)
	if n := countReindexed(before, after); n < 20 {
		t.Fatalf("manifest change reindexed %d packages, want full rebuild", n)
	}
}

func TestIncrementalIdempotent(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	ctx := context.Background()

	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	first := snapshotIndexedAt(t, dbPath)
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	second := snapshotIndexedAt(t, dbPath)
	if len(first) != len(second) {
		t.Fatalf("package counts differ: %d vs %d", len(first), len(second))
	}
	for pkg := range first {
		if first[pkg] != second[pkg] {
			t.Fatalf("package %s changed on idempotent reindex", pkg)
		}
	}
}
