// Package search implements read-only queries over the index database.
package search

import (
	"database/sql"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// FTSQuote wraps a user query as a safe FTS5 MATCH string. Internal double
// quotes are doubled; a prefix star, when requested, is placed outside the
// quotes. Callers must bind this value as a parameter, never concatenate it.
func FTSQuote(q string, prefix bool) string {
	q = strings.ReplaceAll(q, `"`, `""`)
	if prefix {
		return `"` + q + `"*`
	}
	return `"` + q + `"`
}

// SearchByFTS recalls candidates through the two-table FTS router:
// >=3 characters use trigram substring matching; 1-2 characters use the
// unicode61 auxiliary table with prefix matching. Case sensitivity and kind
// filtering are applied in Go because trigram recall is case-insensitive.
func SearchByFTS(db *sql.DB, query string, caseSensitive bool, kind string, limit int) ([]core.Symbol, error) {
	if query == "" || limit <= 0 {
		return nil, nil
	}
	table := "symbols_fts"
	prefix := false
	if len([]rune(query)) < 3 {
		table = "symbols_fts_aux"
		prefix = true
	}
	match := FTSQuote(query, prefix)

	rows, err := db.Query(
		`SELECT s.symbol_id,s.name,s.qualified,s.kind,s.language,s.file,s.line,s.col,s.end_line,s.signature,s.parent_id,s.exported `+
			`FROM `+table+` AS f JOIN symbols AS s ON s.id=f.rowid `+
			`WHERE `+table+` MATCH ? ORDER BY rank LIMIT ?`,
		match, limit*4,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]core.Symbol, 0)
	for rows.Next() {
		s, err := scanSymbol(rows)
		if err != nil {
			return nil, err
		}
		if kind != "" && s.Kind != kind {
			continue
		}
		if caseSensitive && !strings.Contains(s.Name, query) {
			continue
		}
		out = append(out, s)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSymbol(r rowScanner) (core.Symbol, error) {
	var s core.Symbol
	var exported int
	var sig, parent sql.NullString
	err := r.Scan(
		&s.ID, &s.Name, &s.Qualified, &s.Kind, &s.Language, &s.File,
		&s.Line, &s.Col, &s.EndLine, &sig, &parent, &exported,
	)
	if err != nil {
		return s, err
	}
	s.Signature, s.ParentID = sig.String, parent.String
	s.Exported = exported != 0
	return s, nil
}
