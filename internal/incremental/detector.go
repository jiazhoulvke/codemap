// Package incremental detects file changes and computes affected packages.
package incremental

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// Change is one detected file-system change.
type Change struct {
	Path string
	Kind string // new, modified, deleted
}

// ChangeSource is an alternative change detector (e.g. NTFS USN Journal).
// Implementations return the same Change list as Detector.Scan.
type ChangeSource interface {
	Scan() ([]Change, error)
}

// Detector compares the working tree against the files table.
type Detector struct {
	root   string
	db     *sql.DB
	source ChangeSource // optional; nil means the built-in Walk detector
}

func New(root string, db *sql.DB) *Detector {
	return &Detector{root: root, db: db}
}

// NewWithSource returns a Detector that delegates change detection to source.
func NewWithSource(root string, db *sql.DB, source ChangeSource) *Detector {
	return &Detector{root: root, db: db, source: source}
}

type fileRecord struct {
	size, mtime int64
	hash        string
}

func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]), nil
}

func (d *Detector) lastStarted() int64 {
	var raw string
	if err := d.db.QueryRow(`SELECT value FROM metadata WHERE key='index_started_at'`).Scan(&raw); err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(raw, 10, 64)
	return n
}

// isOutOfWorkspace reports whether a normalized path stored in the files
// table lies outside the indexed workspace. Dependency files (standard
// library, module cache) are stored either as "../..." (same drive), as a
// drive-letter absolute path "C:/..." (different drive, filepath.Rel failed),
// as a UNC path "//server/share/...", or as a POSIX absolute path "/usr/...".
// The Walk below never sees these, so treating them as deleted would wipe the
// dependency index on every incremental run.
func isOutOfWorkspace(p string) bool {
	if strings.HasPrefix(p, "../") {
		return true
	}
	// filepath.IsAbs handles "/usr/..." on POSIX and "C:\..." after
	// FromSlash on Windows. On Windows a leading "/" is rooted but not
	// drive-absolute, so treat it as absolute explicitly (POSIX-style path).
	if strings.HasPrefix(p, "/") || filepath.IsAbs(filepath.FromSlash(p)) {
		return true
	}
	if len(p) >= 3 && p[1] == ':' && p[2] == '/' &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return true
	}
	// UNC share: //server/share/...
	if strings.HasPrefix(p, "//") {
		return true
	}
	return false
}

// isIndexableSource reports whether a path has an extension claimed by any
// registered language plugin.
func isIndexableSource(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	// .go is always indexable (the original behavior), even in test binaries
	// that do not blank-import any plugin.
	if ext == ".go" {
		return true
	}
	for _, p := range core.All() {
		for _, e := range p.Extensions() {
			if ext == strings.ToLower(e) {
				return true
			}
		}
	}
	return false
}

// isNonIndexedTest reports whether a JS/TS file is a test/spec file that the
// plugin deliberately excludes.
func isNonIndexedTest(base string) bool {
	for _, suffix := range []string{
		".test.ts", ".test.tsx", ".spec.ts", ".spec.tsx",
		".test.js", ".test.jsx", ".spec.js", ".spec.jsx",
		".test.vue", ".spec.vue",
	} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

// hasBuildConstraint reports whether a Go file declares a //go:build
// constraint. Such files are excluded from the default build (and therefore
// from the index) unless their tag happens to be active. We deliberately
// treat any constraint as "not indexed": the cost of a rare false negative
// for an always-active tag is far lower than reindexing build-tagged files
// on every incremental run.
func hasBuildConstraint(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			if strings.HasPrefix(line, "//go:build") || strings.HasPrefix(line, "// +build") {
				return true
			}
			continue
		}
		break // past the header/comment block
	}
	return false
}

// excludedDir reports whether a directory should be skipped. The rule covers
// .git, .worktrees (git worktrees get their own index), vendor, testdata and
// any directory whose name starts with '_'.
func excludedDir(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, p := range parts {
		if p == ".git" || p == ".worktrees" || p == "testdata" || strings.HasPrefix(p, "_") {
			return true
		}
	}
	return false
}

// Scan returns changed files. It uses a size+mtime fast path, falls back to
// SHA-256, and uses the index-start wall clock as the high-water mark.
func (d *Detector) Scan() ([]Change, error) {
	if d.source != nil {
		return d.source.Scan()
	}
	known := make(map[string]fileRecord)
	rows, err := d.db.Query(`SELECT path,size,mtime_ns,content_hash FROM files`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var path, hash string
		var size, mtime int64
		if err := rows.Scan(&path, &size, &mtime, &hash); err != nil {
			rows.Close()
			return nil, err
		}
		// Dependency files are out-of-workspace; skip them here (see
		// isOutOfWorkspace). Their changes are driven by go.mod/go.sum
		// instead (manifest change -> full rebuild).
		if isOutOfWorkspace(path) {
			continue
		}
		known[path] = fileRecord{size: size, mtime: mtime, hash: hash}
	}
	rows.Close()

	watermark := d.lastStarted()
	changes := make([]Change, 0)
	err = filepath.Walk(d.root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			rel, relErr := filepath.Rel(d.root, path)
			if relErr == nil && excludedDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		base := filepath.Base(path)
		rel := core.NormalizePath(d.root, path)
		switch base {
		case "go.mod", "go.work", "composer.json", "composer.lock", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt":
			// Manifests are tracked in metadata, not in files (they are not
			// part of CompiledGoFiles).
			var stored string
			_ = d.db.QueryRow(`SELECT value FROM metadata WHERE key=?`, "manifest_"+base).Scan(&stored)
			if stored == "" {
				return nil
			}
			actual, err := hashFile(path)
			if err != nil {
				return nil
			}
			if stored != actual {
				changes = append(changes, Change{Path: rel, Kind: "modified"})
			}
			return nil
		}
		if !isIndexableSource(path) {
			return nil
		}
		rec, ok := known[rel]
		if !ok {
			// Test files and build-tagged files are never in the files table
			// (Go uses Tests:false; JS/TS skips *.test/*.spec). Skipping them
			// avoids treating them as new on every incremental run.
			if strings.HasSuffix(base, "_test.go") || hasBuildConstraint(path) || isNonIndexedTest(base) {
				return nil
			}
			changes = append(changes, Change{Path: rel, Kind: "new"})
			return nil
		}
		delete(known, rel)

		mtime := info.ModTime().UnixNano()
		if info.Size() == rec.size && mtime == rec.mtime && mtime < watermark {
			return nil
		}
		sum, err := hashFile(path)
		if err != nil {
			return nil
		}
		if sum == rec.hash {
			// Content is unchanged; refresh stat hints only.
			_, _ = d.db.Exec(`UPDATE files SET size=?,mtime_ns=? WHERE path=?`, info.Size(), mtime, rel)
			return nil
		}
		changes = append(changes, Change{Path: rel, Kind: "modified"})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for rel := range known {
		changes = append(changes, Change{Path: rel, Kind: "deleted"})
	}

	// A local replace target's .go files are outside the Walk, so edits to
	// them would otherwise go unnoticed. Compare their source hash with the
	// value recorded at index time; a difference is a manifest change and
	// forces a full rebuild (same as editing go.mod itself).
	var storedLocal string
	_ = d.db.QueryRow(`SELECT value FROM metadata WHERE key='manifest_local_replaces'`).Scan(&storedLocal)
	if storedLocal != "" {
		getMeta := func(key string) (string, error) {
			var v string
			if err := d.db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&v); err != nil {
				if err == sql.ErrNoRows {
					return "", nil
				}
				return "", err
			}
			return v, nil
		}
		currentLocal, _, err := localReplaceHashCached(d.root, getMeta)
		// An empty current hash means the replace target was deleted or all
		// its .go files are gone. That is still a change worth a full rebuild
		// (the indexed dependency data is now stale).
		if err == nil && currentLocal != storedLocal {
			changes = append(changes, Change{Path: "go.mod", Kind: "modified"})
		}
	}

	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Path != changes[j].Path {
			return changes[i].Path < changes[j].Path
		}
		return changes[i].Kind < changes[j].Kind
	})
	return changes, nil
}

// The following exported wrappers let the optional USN change source reuse
// the same reconciliation rules as the Walk-based detector. They are thin
// pass-throughs so the two detection paths cannot drift semantically.

// IsIndexable reports whether an absolute path is an indexable source file.
func IsIndexable(path string) bool { return isIndexableSource(path) }

// HashFile returns the SHA-256 of a file's contents.
func HashFile(path string) (string, error) { return hashFile(path) }

// CheckManifests detects changes to manifest files (go.mod, pyproject.toml,
// etc.) by comparing their hashes with the values recorded at index time.
func CheckManifests(root string, db *sql.DB) []Change {
	out := make([]Change, 0)
	manifests := []string{
		"go.mod", "go.work", "composer.json", "composer.lock",
		"package-lock.json", "yarn.lock", "pnpm-lock.yaml",
		"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt",
	}
	for _, base := range manifests {
		var stored string
		_ = db.QueryRow(`SELECT value FROM metadata WHERE key=?`, "manifest_"+base).Scan(&stored)
		if stored == "" {
			continue
		}
		path := filepath.Join(root, base)
		actual, err := hashFile(path)
		if err != nil || stored == actual {
			continue
		}
		out = append(out, Change{Path: core.NormalizePath(root, path), Kind: "modified"})
	}
	return out
}
