package analyze_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

// workspaceSymbolIDs returns the sorted symbol IDs of workspace packages from
// a database, so results can be compared byte-for-byte across runs.
func workspaceSymbolIDs(t *testing.T, dbPath string) []string {
	t.Helper()
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT symbol_id FROM symbols WHERE pkg_path LIKE 'example.com/fixture/%' ORDER BY symbol_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// Regression for H1: --index-deps used to emit a second PackageIndex with the
// same PkgPath as a workspace package but with empty symbols. Because
// WritePackages deletes a package's symbols before writing, an unstable sort
// could order the empty entry last and silently wipe workspace symbols.
func TestIndexDepsDoesNotClobberWorkspaceSymbols(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath, IndexDeps: true, DepDepth: config.DefaultDepDepth}
	ctx := context.Background()

	// Baseline without --index-deps.
	basePath := filepath.Join(t.TempDir(), "base.db")
	baseCfg := &config.Config{Root: root, IndexPath: basePath}
	if err := analyze.RunIndex(ctx, baseCfg); err != nil {
		t.Fatal(err)
	}
	want := workspaceSymbolIDs(t, basePath)
	if len(want) == 0 {
		t.Fatal("baseline index has no workspace symbols")
	}

	// Repeated --index-deps runs must be identical to the baseline and to each other.
	for i := 0; i < 3; i++ {
		if err := analyze.RunIndex(ctx, cfg); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		got := workspaceSymbolIDs(t, dbPath)
		if !equalStrings(got, want) {
			t.Fatalf("run %d: workspace symbols clobbered: got %d IDs, want %d", i, len(got), len(want))
		}
	}

	// External interface method set must still be present.
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`, "go:io#Writer").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("external io.Writer method set count = %d, want 1", count)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// countPackageRows counts rows for a package across all index tables.
func countPackageRows(t *testing.T, dbPath, pkgSuffix string) map[string]int {
	t.Helper()
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	like := "%" + pkgSuffix
	out := map[string]int{}
	for table, query := range map[string]string{
		"packages":    `SELECT count(*) FROM packages WHERE pkg_path LIKE ?`,
		"symbols":     `SELECT count(*) FROM symbols WHERE pkg_path LIKE ?`,
		"files":       `SELECT count(*) FROM files WHERE pkg_path LIKE ?`,
		"method_sets": `SELECT count(*) FROM method_sets WHERE type_symbol_id LIKE ?`,
		"refs":        `SELECT count(*) FROM refs WHERE file LIKE ?`,
	} {
		var n int
		if err := db.QueryRow(query, like).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out[table] = n
	}
	return out
}

// Regression for H2: a full rebuild must remove ghost entries for packages
// that disappeared from disk. Both --full and manifest-change-triggered
// rebuilds go through fullIndex and must reconcile the path set.
func TestFullRebuildRemovesGhostPackages(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	ctx := context.Background()

	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	before := countPackageRows(t, dbPath, "p29")
	if before["packages"] == 0 || before["symbols"] == 0 {
		t.Fatalf("precondition: p29 not indexed: %v", before)
	}

	// Remove a package from disk, then force a full rebuild with --full.
	if err := os.RemoveAll(filepath.Join(root, "p29")); err != nil {
		t.Fatal(err)
	}
	cfg.Full = true
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	after := countPackageRows(t, dbPath, "p29")
	for table, n := range after {
		if n != 0 {
			t.Fatalf("after --full, ghost p29 remains in %s: %d rows", table, n)
		}
	}

	// Also verify the manifest-change-triggered full rebuild path: remove
	// another package and modify go.mod, then run an incremental index.
	if err := os.RemoveAll(filepath.Join(root, "p28")); err != nil {
		t.Fatal(err)
	}
	cfg.Full = false
	manifest := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(data, []byte("\n// manifest changed\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := analyze.RunIndex(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	afterManifest := countPackageRows(t, dbPath, "p28")
	for table, n := range afterManifest {
		if n != 0 {
			t.Fatalf("after manifest rebuild, ghost p28 remains in %s: %d rows", table, n)
		}
	}
}

// Ensure live workspace packages survive the ghost pruning step.
func TestFullRebuildKeepsLivePackages(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath, Full: true}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	ids := workspaceSymbolIDs(t, dbPath)
	if len(ids) == 0 {
		t.Fatal("live workspace symbols were pruned")
	}
	// A representative unexported function and a generic method must survive.
	joined := strings.Join(ids, "\n")
	for _, want := range []string{
		"go:example.com/fixture/p00#helper",
		"go:example.com/fixture/p10#Box.Get",
	} {
		if !contains(ids, want) {
			t.Fatalf("live symbol %q missing after full rebuild\n%s", want, joined)
		}
	}
}

func contains(list []string, want string) bool {
	i := sort.SearchStrings(list, want)
	return i < len(list) && list[i] == want
}

// Regression for M1: a full index must not persist a call reference and a
// use reference at the same position for the same callee.
func TestFullIndexHasNoDuplicateCallUseRefs(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Self-join on the exact call site: same target, file, line and column.
	rows, err := db.Query(
		`SELECT c.to_symbol_id, c.file, c.line, c.col FROM refs AS c
		 JOIN refs AS u ON c.to_symbol_id=u.to_symbol_id AND c.file=u.file
		 AND c.line=u.line AND c.col=u.col
		 WHERE c.kind='call' AND u.kind='use' LIMIT 10`,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	dupCount := 0
	for rows.Next() {
		var to, file string
		var line, col int
		if err := rows.Scan(&to, &file, &line, &col); err != nil {
			t.Fatal(err)
		}
		dupCount++
		t.Errorf("duplicate call/use at %s:%d:%d -> %s", file, line, col, to)
	}
	if dupCount != 0 {
		t.Fatalf("found %d duplicate call/use references in index", dupCount)
	}
}

// Regression for M3: --jobs controls worker count but must not change the
// resulting index. Index the same fixture with jobs=1, jobs=4 and automatic
// (0) and compare the full symbol/ref/method-set row sets.
func TestJobsProduceIdenticalIndex(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)

	type snapshot struct {
		symbols, refs, methods []string
	}
	snapshots := make([]snapshot, 0, 3)
	for _, jobs := range []int{1, 4, 0} {
		dbPath := filepath.Join(t.TempDir(), "index.db")
		cfg := &config.Config{Root: root, IndexPath: dbPath, Jobs: jobs}
		if err := analyze.RunIndex(context.Background(), cfg); err != nil {
			t.Fatalf("jobs=%d: %v", jobs, err)
		}
		db, err := storage.Open(dbPath, true)
		if err != nil {
			t.Fatal(err)
		}
		var s snapshot
		for _, q := range []struct {
			query string
			dest  *[]string
		}{
			{`SELECT symbol_id FROM symbols ORDER BY symbol_id`, &s.symbols},
			{`SELECT to_symbol_id||'|'||file||':'||line||':'||col||'|'||kind FROM refs ORDER BY 1`, &s.refs},
			{`SELECT type_symbol_id||'|'||methods FROM method_sets ORDER BY type_symbol_id`, &s.methods},
		} {
			rows, err := db.Query(q.query)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var v string
				if err := rows.Scan(&v); err != nil {
					t.Fatal(err)
				}
				*q.dest = append(*q.dest, v)
			}
			rows.Close()
		}
		db.Close()
		if len(s.symbols) == 0 {
			t.Fatalf("jobs=%d produced no symbols", jobs)
		}
		snapshots = append(snapshots, s)
	}

	for i := 1; i < len(snapshots); i++ {
		if !reflect.DeepEqual(snapshots[0], snapshots[i]) {
			t.Fatalf("jobs variant %d produced a different index:\nsymbols equal=%v refs equal=%v methods equal=%v",
				i, equalStrings(snapshots[0].symbols, snapshots[i].symbols),
				equalStrings(snapshots[0].refs, snapshots[i].refs),
				equalStrings(snapshots[0].methods, snapshots[i].methods))
		}
	}
}

// Regression for M4 (phantom ParentID): package-level types/vars/consts used
// to get ParentID "go:pkg#" — an ID that fails core.ValidateID and resolves
// to no symbol. They must use the plain package path instead.
func TestPackageLevelParentIDIsValid(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT symbol_id,name,parent_id FROM symbols WHERE kind IN ('type','struct','interface','variable','constant')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	checked := 0
	for rows.Next() {
		var id, name, parent string
		if err := rows.Scan(&id, &name, &parent); err != nil {
			t.Fatal(err)
		}
		if parent == "" {
			t.Errorf("%s: package-level symbol %q has empty parent", id, name)
			continue
		}
		if strings.HasSuffix(parent, "#") {
			t.Errorf("%s: phantom parent ID %q for %q", id, parent, name)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no package-level symbols to validate")
	}
}

// Regression for M4 (packages pollution): --index-deps used to write one
// packages row per stdlib dependency with export_hash=”, inflating the
// workspace package count. Dependency entries now persist only method sets.
func TestIndexDepsIndexesDependenciesFully(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath, IndexDeps: true, DepDepth: config.DefaultDepDepth}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// With --index-deps the full dependency closure is indexed like workspace
	// packages: packages, files, symbols and method sets all persist.
	var total, emptyHash int
	if err := db.QueryRow(`SELECT count(*) FROM packages`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM packages WHERE export_hash=''`).Scan(&emptyHash); err != nil {
		t.Fatal(err)
	}
	if total <= 31 {
		t.Fatalf("packages rows = %d, want >31 (workspace + dependency closure)", total)
	}
	if emptyHash != 0 {
		t.Fatalf("packages with empty export_hash = %d, want 0", emptyHash)
	}
	// Standard library symbols and method sets are queryable.
	var ioSymbols int
	if err := db.QueryRow(`SELECT count(*) FROM symbols WHERE pkg_path='io'`).Scan(&ioSymbols); err != nil {
		t.Fatal(err)
	}
	if ioSymbols == 0 {
		t.Fatal("no io package symbols indexed")
	}
	var ms int
	if err := db.QueryRow(`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`, "go:io#Writer").Scan(&ms); err != nil {
		t.Fatal(err)
	}
	if ms != 1 {
		t.Fatalf("io.Writer method set count = %d, want 1", ms)
	}
	var depFiles int
	if err := db.QueryRow(`SELECT count(*) FROM files WHERE pkg_path='io' OR pkg_path LIKE 'io/%'`).Scan(&depFiles); err != nil {
		t.Fatal(err)
	}
	if depFiles == 0 {
		t.Fatal("dependency files were not registered")
	}
}

// Regression for M4: a full rebuild with --index-deps disabled must prune
// method sets left behind by an earlier --index-deps run.
func TestFullRebuildPrunesStaleExternalMethodSets(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	ctx := context.Background()

	if err := analyze.RunIndex(ctx, &config.Config{Root: root, IndexPath: dbPath, IndexDeps: true, DepDepth: config.DefaultDepDepth}); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	var before int
	if err := db.QueryRow(`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`, "go:io#Writer").Scan(&before); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if before != 1 {
		t.Fatalf("precondition: io.Writer method set missing")
	}

	// Turn off --index-deps and force a full rebuild; stale external method
	// sets must be removed because external paths are no longer in keep.
	if err := analyze.RunIndex(ctx, &config.Config{Root: root, IndexPath: dbPath, IndexDeps: false, Full: true}); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var after int
	if err := db.QueryRow(`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`, "go:io#Writer").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != 0 {
		t.Fatalf("stale external io.Writer method set remains after rebuild: %d", after)
	}
	// Workspace method sets must survive.
	var ws int
	if err := db.QueryRow(`SELECT count(*) FROM method_sets WHERE type_symbol_id=?`, "go:example.com/fixture/p00#Greeter").Scan(&ws); err != nil {
		t.Fatal(err)
	}
	if ws != 1 {
		t.Fatalf("workspace Greeter method set lost after rebuild: %d", ws)
	}
}

// Regression for M5: impls must find a type that satisfies an interface
// solely through pointer-receiver methods (*MemStore implements Store).
func TestImplsFindsPointerReceiverImplementation(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot(t), root)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: root, IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.Query(
		`SELECT methods FROM method_sets WHERE type_symbol_id=?`,
		"go:example.com/fixture/ptrrecv#Store",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		rows.Close()
		t.Fatal("Store interface method set missing")
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()

	// Drive the same query path the CLI uses.
	got, err := search.FindImplementations(db, "go:example.com/fixture/ptrrecv#Store")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(got, "go:example.com/fixture/ptrrecv#MemStore") {
		t.Fatalf("pointer-receiver implementation missing from impls: %v", got)
	}
	if !contains(got, "go:example.com/fixture/ptrrecv#ValueStore") {
		t.Fatalf("value-receiver implementation missing from impls: %v", got)
	}
}
