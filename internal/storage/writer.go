package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// normalizeForFTS splits camelCase and snake_case identifiers into
// space-separated lowercase tokens for the unicode61 auxiliary FTS table.
func normalizeForFTS(name string) string {
	runes := []rune(name)
	tokens := make([]string, 0)
	cur := make([]rune, 0, len(runes))
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if r == '_' || r == '-' || r == '.' {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) {
			prevLower := unicode.IsLower(runes[i-1])
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if prevLower || nextLower {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return strings.Join(tokens, " ")
}

func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

// WritePackages writes a batch of packages atomically. Old rows for each
// package are removed first so reindexing is idempotent.
func WritePackages(db *sql.DB, packages []core.PackageIndex, root string, indexStartedAt int64) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("storage: begin write: %w", err)
	}
	defer tx.Rollback()

	// Deterministic order across calls.
	ordered := append([]core.PackageIndex(nil), packages...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].PkgPath < ordered[j].PkgPath })
	for _, pkg := range ordered {
		if err := writePackage(tx, pkg, root, indexStartedAt); err != nil {
			return err
		}
	}
	// The high-water mark is committed in the same transaction as the index
	// data so a failed write never advances the watermark.
	if _, err := tx.Exec(
		`INSERT INTO metadata(key,value) VALUES('index_started_at',?) `+
			`ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		strconv.FormatInt(indexStartedAt, 10),
	); err != nil {
		return fmt.Errorf("storage: write watermark: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: commit write: %w", err)
	}
	return nil
}

func writePackage(tx *sql.Tx, pkg core.PackageIndex, root string, indexStartedAt int64) error {
	oldFiles := make([]string, 0)
	rows, err := tx.Query(`SELECT path FROM files WHERE pkg_path=?`, pkg.PkgPath)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			rows.Close()
			return err
		}
		oldFiles = append(oldFiles, f)
	}
	rows.Close()

	// Derive the language prefix from the package's own symbols so that the
	// deletion logic stays language-neutral.
	lang := "go"
	for _, s := range pkg.Symbols {
		if i := strings.Index(s.ID, ":"); i > 0 {
			lang = s.ID[:i]
			break
		}
	}
	prefix := lang + ":" + pkg.PkgPath + "#"

	// Dependency packages (External) are indexed in full, just like workspace
	// packages: their symbols, references and method sets all go into the same
	// database. The External flag is a model-level marker for consumers (e.g.
	// result ordering); it does not change persistence.

	// Method-set IDs share the package prefix with symbol IDs, but their
	// type symbols are not always present in symbols (e.g. test fixtures).
	// Delete by prefix in Go to avoid SQL LIKE wildcard issues in import paths.
	if err := deleteMethodSetsByPrefix(tx, prefix); err != nil {
		return err
	}

	allFiles := append([]string(nil), oldFiles...)
	allFiles = append(allFiles, pkg.Summary.Files...)
	sort.Strings(allFiles)
	for _, f := range allFiles {
		if _, err := tx.Exec(`DELETE FROM refs WHERE file=?`, f); err != nil {
			return err
		}
	}

	// Also delete references emitted by this package when no file list is
	// available (e.g. synthesized packages in tests).
	refRows, err := tx.Query(`SELECT id, from_symbol_id FROM refs`)
	if err != nil {
		return err
	}
	refIDs := make([]int64, 0)
	for refRows.Next() {
		var id int64
		var from sql.NullString
		if err := refRows.Scan(&id, &from); err != nil {
			refRows.Close()
			return err
		}
		if from.Valid && strings.HasPrefix(from.String, prefix) {
			refIDs = append(refIDs, id)
		}
	}
	refRows.Close()
	for _, id := range refIDs {
		if _, err := tx.Exec(`DELETE FROM refs WHERE id=?`, id); err != nil {
			return err
		}
	}
	for _, stmt := range []struct {
		query string
		arg   string
	}{
		{`DELETE FROM symbols WHERE pkg_path=?`, pkg.PkgPath},
		{`DELETE FROM files WHERE pkg_path=?`, pkg.PkgPath},
	} {
		if _, err := tx.Exec(stmt.query, stmt.arg); err != nil {
			return err
		}
	}

	symbols := append([]core.Symbol(nil), pkg.Symbols...)
	sort.Slice(symbols, func(i, j int) bool { return symbols[i].ID < symbols[j].ID })
	for _, s := range symbols {
		exported := 0
		if s.Exported {
			exported = 1
		}
		_, err := tx.Exec(
			`INSERT INTO symbols(symbol_id,name,qualified,normalized,kind,language,file,line,col,end_line,signature,parent_id,exported,pkg_path) `+
				`VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			s.ID, s.Name, s.Qualified, normalizeForFTS(s.Name), s.Kind, s.Language,
			s.File, s.Line, s.Col, s.EndLine, s.Signature, s.ParentID, exported, pkg.PkgPath,
		)
		if err != nil {
			return fmt.Errorf("storage: insert symbol %q: %w", s.ID, err)
		}
	}

	refs := append([]core.Reference(nil), pkg.References...)
	sort.Slice(refs, func(i, j int) bool {
		a, b := refs[i], refs[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.ToSymbolID < b.ToSymbolID
	})
	for _, r := range refs {
		_, err := tx.Exec(
			`INSERT INTO refs(from_symbol_id,to_symbol_id,file,line,col,kind,role) VALUES(?,?,?,?,?,?,?)`,
			nullableString(r.FromSymbolID), r.ToSymbolID, r.File, r.Line, r.Col, r.Kind, r.Role,
		)
		if err != nil {
			return fmt.Errorf("storage: insert reference: %w", err)
		}
	}

	if err := writeMethodSets(tx, pkg.MethodSets); err != nil {
		return err
	}

	depsJSON, err := json.Marshal(pkg.Summary.Imports)
	if err != nil {
		return err
	}
	illTyped := 0
	if pkg.Summary.IllTyped {
		illTyped = 1
	}
	_, err = tx.Exec(
		`INSERT INTO packages(pkg_path,language,export_hash,deps,ill_typed,indexed_at) VALUES(?,?,?,?,?,?) `+
			`ON CONFLICT(pkg_path) DO UPDATE SET language=excluded.language, export_hash=excluded.export_hash, `+
			`deps=excluded.deps, ill_typed=excluded.ill_typed, indexed_at=excluded.indexed_at`,
		pkg.PkgPath, "go", pkg.Summary.ExportHash, string(depsJSON), illTyped, indexStartedAt,
	)
	if err != nil {
		return fmt.Errorf("storage: upsert package %q: %w", pkg.PkgPath, err)
	}

	files := append([]string(nil), pkg.Summary.Files...)
	sort.Strings(files)
	for _, f := range files {
		var size, mtime int64
		hash := pkg.Summary.FileHashes[f]
		if full := filepath.Join(root, filepath.FromSlash(f)); root != "" {
			if info, statErr := os.Stat(full); statErr == nil {
				size = info.Size()
				mtime = info.ModTime().UnixNano()
			}
		}
		if hash == "" {
			if h, hashErr := hashFile(filepath.Join(root, filepath.FromSlash(f))); hashErr == nil {
				hash = h
			}
		}
		_, err := tx.Exec(
			`INSERT INTO files(path,size,mtime_ns,content_hash,language,pkg_path,indexed_at) VALUES(?,?,?,?,?,?,?) `+
				`ON CONFLICT(path) DO UPDATE SET size=excluded.size, mtime_ns=excluded.mtime_ns, `+
				`content_hash=excluded.content_hash, language=excluded.language, pkg_path=excluded.pkg_path, indexed_at=excluded.indexed_at`,
			f, size, mtime, hash, "go", pkg.PkgPath, indexStartedAt,
		)
		if err != nil {
			return fmt.Errorf("storage: upsert file %q: %w", f, err)
		}
	}
	return nil
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// deleteMethodSetsByPrefix removes method sets whose symbol IDs start with
// prefix. The prefix comparison happens in Go to avoid SQL LIKE wildcard
// issues in import paths.
func deleteMethodSetsByPrefix(tx *sql.Tx, prefix string) error {
	rows, err := tx.Query(`SELECT type_symbol_id FROM method_sets`)
	if err != nil {
		return err
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if strings.HasPrefix(id, prefix) {
			if _, err := tx.Exec(`DELETE FROM method_sets WHERE type_symbol_id=?`, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeMethodSets inserts method sets in deterministic order.
func writeMethodSets(tx *sql.Tx, sets []core.MethodSet) error {
	ordered := append([]core.MethodSet(nil), sets...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].TypeSymbolID < ordered[j].TypeSymbolID })
	for _, ms := range ordered {
		methodsJSON, err := json.Marshal(ms.Methods)
		if err != nil {
			return err
		}
		isInterface, tricky := 0, 0
		if ms.IsInterface {
			isInterface = 1
		}
		if ms.Tricky {
			tricky = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO method_sets(type_symbol_id,is_interface,method_count,tricky,methods) VALUES(?,?,?,?,?)`,
			ms.TypeSymbolID, isInterface, len(ms.Methods), tricky, string(methodsJSON),
		); err != nil {
			return fmt.Errorf("storage: insert method set %q: %w", ms.TypeSymbolID, err)
		}
	}
	return nil
}
