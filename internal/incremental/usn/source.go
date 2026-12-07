// Package usn implements change detection using the NTFS USN Change Journal.
// It is opt-in via `codemap index --usn` and requires an elevated terminal.
package usn

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/incremental"
)

// Source detects changes from the USN Journal.
type Source struct {
	root string
	db   *sql.DB
}

// New creates a USN change source.
func New(root string, db *sql.DB) *Source {
	return &Source{root: root, db: db}
}

// Scan implements incremental.ChangeSource.
func (s *Source) Scan() ([]incremental.Change, error) {
	volume := volumeForRoot(s.root)
	if volume == "" {
		return nil, fmt.Errorf("--usn requires an absolute Windows path; got %q", s.root)
	}
	reader := activeReader()
	cur, err := reader.query(volume)
	if err != nil {
		return nil, err
	}
	st := newState(s.db)
	savedJournal, savedVolume, _, next := st.load()
	if savedJournal != "" && (savedJournal != cur.JournalID || savedVolume != volume) {
		return nil, fmt.Errorf("USN journal identity changed (journal id or volume); re-run with --full to rebuild")
	}
	if next == 0 {
		next = cur.FirstUSN
	}
	if cur.FirstUSN > next {
		return nil, fmt.Errorf("USN journal records have been overwritten; re-run with --full to rebuild")
	}

	records, err := reader.readFrom(volume, next)
	if err != nil {
		return nil, err
	}

	debug := os.Getenv("CODEMAP_USN_DEBUG") == "1"

	// Pre-filter: most journal records are OS noise (antivirus DBs, temp
	// files, browser caches). Resolving each one's parent via fsutil costs a
	// process spawn per record and made large repos unusable (100s+). Only
	// resolve records whose file name is known in the index OR has an
	// indexable extension.
	interesting := s.loadInterestingNames()
	if debug {
		fmt.Fprintf(os.Stderr, "[usn debug] %d records, %d interesting names\n", len(records), len(interesting))
	}

	cache := make(map[string]string) // parentRef -> absolute dir ("" = failed)
	type candidate struct {
		path string
		kind string
	}
	candidates := make([]candidate, 0)
	for _, r := range records {
		if !r.contentChanged() || r.isRenameOld() {
			continue
		}
		if !interesting[r.FileName] && !hasIndexableExt(r.FileName) {
			continue
		}
		dir, ok := cache[r.ParentRef]
		if !ok {
			dir, err = reader.resolvePath(volume, r.ParentRef)
			if err != nil {
				if debug {
					fmt.Fprintf(os.Stderr, "[usn debug] skip USN=%d parent %s: %v\n", r.USN, r.ParentRef, err)
				}
				cache[r.ParentRef] = ""
				continue
			}
			dir = filepath.Clean(strings.TrimRight(dir, `\`))
			cache[r.ParentRef] = dir
		}
		if dir == "" {
			continue
		}
		var abs string
		if r.FullPath != "" {
			abs = filepath.Clean(strings.TrimRight(r.FullPath, `\`))
		} else if r.isDelete() {
			abs = filepath.Join(dir, r.FileName)
		} else {
			abs, err = reader.resolvePath(volume, r.FileRef)
			if err != nil || abs == "" {
				abs = filepath.Join(dir, r.FileName)
			} else {
				abs = filepath.Clean(strings.TrimRight(abs, `\`))
			}
		}
		rel, ok := workspaceRel(s.root, abs)
		if !ok {
			continue
		}
		kind := "modified"
		switch {
		case r.isDelete():
			kind = "deleted"
		case r.isCreate():
			kind = "new"
		}
		candidates = append(candidates, candidate{path: rel, kind: kind})
		if debug {
			fmt.Fprintf(os.Stderr, "[usn debug] USN=%d file=%q -> %q (%s)\n", r.USN, r.FileName, rel, kind)
		}
	}

	// Keep the last event per path (USN records are chronological).
	last := make(map[string]string, len(candidates))
	for _, c := range candidates {
		last[c.path] = c.kind
	}

	changes := make([]incremental.Change, 0, len(last))
	for path, kind := range last {
		if kind == "deleted" {
			changes = append(changes, incremental.Change{Path: path, Kind: "deleted"})
			continue
		}
		k, relevant := reconcilePath(s.root, s.db, path, kind)
		if relevant {
			changes = append(changes, incremental.Change{Path: path, Kind: k})
		}
	}

	changes = append(changes, incremental.CheckManifests(s.root, s.db)...)
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Path != changes[j].Path {
			return changes[i].Path < changes[j].Path
		}
		return changes[i].Kind < changes[j].Kind
	})

	if len(records) > 0 {
		if err := st.save(cur.JournalID, volume, "", lastUSN(records)+1); err != nil {
			return nil, fmt.Errorf("save USN cursor: %w", err)
		}
	}
	return changes, nil
}

// loadInterestingNames returns the basenames of all indexed files.
func (s *Source) loadInterestingNames() map[string]bool {
	out := make(map[string]bool)
	rows, err := s.db.Query(`SELECT path FROM files`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if rows.Scan(&path) == nil && !isOutOfWorkspace(path) {
			out[filepath.Base(path)] = true
		}
	}
	return out
}

func isOutOfWorkspace(path string) bool {
	return strings.HasPrefix(path, "../") ||
		(strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//")) ||
		(len(path) >= 2 && path[1] == ':') ||
		strings.HasPrefix(path, `\\`)
}

func hasIndexableExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go", ".mod", ".sum", ".work", ".ts", ".tsx", ".js", ".jsx", ".vue", ".php", ".py", ".pyi":
		return true
	}
	return false
}

func volumeForRoot(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	vol := filepath.VolumeName(abs)
	if vol == "" {
		return ""
	}
	return strings.TrimSuffix(vol, `\`)
}

// workspaceRel converts an absolute path to a normalized workspace-relative
// path, returning false when the path is outside the workspace.
func workspaceRel(root, abs string) (string, bool) {
	abs = strings.TrimPrefix(abs, `\\?\`)
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	return core.NormalizePath(root, filepath.Join(root, rel)), true
}

// reconcilePath applies the Walk detector's new/modified rules to one path.
func reconcilePath(root string, db *sql.DB, rel, suggested string) (string, bool) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(abs)
	if err != nil {
		return "deleted", true
	}
	if info.IsDir() || !incremental.IsIndexable(abs) {
		return "", false
	}
	var size, mtime int64
	var hash string
	err = db.QueryRow(`SELECT size,mtime_ns,content_hash FROM files WHERE path=?`, rel).
		Scan(&size, &mtime, &hash)
	if err != nil {
		if suggested == "deleted" {
			return "", false
		}
		return "new", true
	}
	newMtime := info.ModTime().UnixNano()
	if info.Size() == size && newMtime == mtime {
		return "", false
	}
	sum, err := incremental.HashFile(abs)
	if err != nil {
		return "", false
	}
	if sum == hash {
		_, _ = db.Exec(`UPDATE files SET size=?,mtime_ns=? WHERE path=?`, info.Size(), newMtime, rel)
		return "", false
	}
	return "modified", true
}

// SeedAfterFullIndex records the current USN head as the cursor after a full
// rebuild. Best-effort: no cursor is saved when the volume has no journal.
func SeedAfterFullIndex(root string, db *sql.DB) {
	volume := volumeForRoot(root)
	if volume == "" {
		return
	}
	reader := activeReader()
	cur, err := reader.query(volume)
	if err != nil {
		return
	}
	st := newState(db)
	_ = st.save(cur.JournalID, volume, "", cur.NextUSN)
}
