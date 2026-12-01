package search

import (
	"database/sql"
)

// RefResult is one reference row enriched with an external flag.
type RefResult struct {
	FromSymbolID string
	ToSymbolID   string
	File         string
	Line         int
	Col          int
	Kind         string
	Role         string
	External     bool
}

// FindReferences returns references for a symbol. incoming=true finds rows
// that target the symbol (refs query); incoming=false finds rows emitted by
// the symbol. Targets without a symbols row are marked external.
func FindReferences(db *sql.DB, symbolID string, incoming bool) ([]RefResult, error) {
	column := "to_symbol_id"
	if !incoming {
		column = "from_symbol_id"
	}
	rows, err := db.Query(
		`SELECT from_symbol_id,to_symbol_id,file,line,col,kind,role FROM refs WHERE `+column+`=? ORDER BY file,line,col`,
		symbolID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RefResult, 0)
	for rows.Next() {
		var r RefResult
		var from sql.NullString
		if err := rows.Scan(&from, &r.ToSymbolID, &r.File, &r.Line, &r.Col, &r.Kind, &r.Role); err != nil {
			return nil, err
		}
		r.FromSymbolID = from.String
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM symbols WHERE symbol_id=?`, r.ToSymbolID).Scan(&n); err != nil {
			return nil, err
		}
		r.External = n == 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// FindCallers groups call references by their enclosing function.
func FindCallers(db *sql.DB, symbolID string) ([]RefResult, error) {
	rows, err := db.Query(
		`SELECT from_symbol_id,to_symbol_id,file,line,col,kind,role FROM refs `+
			`WHERE to_symbol_id=? AND kind='call' ORDER BY from_symbol_id,file,line,col`,
		symbolID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RefResult, 0)
	seen := make(map[string]bool)
	for rows.Next() {
		var r RefResult
		var from sql.NullString
		if err := rows.Scan(&from, &r.ToSymbolID, &r.File, &r.Line, &r.Col, &r.Kind, &r.Role); err != nil {
			return nil, err
		}
		r.FromSymbolID = from.String
		if seen[r.FromSymbolID] {
			continue
		}
		seen[r.FromSymbolID] = true
		out = append(out, r)
	}
	return out, rows.Err()
}
