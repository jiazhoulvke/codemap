package lsp

import (
	"strings"
	"unicode"

	"github.com/jiazhoulvke/codemap/internal/search"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// resolveAt resolves the symbol under the cursor using the three-step
// strategy from §6.2: definition line, reference line, nearest column.
func (s *Server) resolveAt(uri string, pos protocol.Position) (string, error) {
	rel := s.cfg.NormalizeRelative(uri)
	if rel == "" {
		return "", search.ErrNotFound
	}
	lineNo := int(pos.Line) + 1 // LSP 0-based -> DB 1-based
	lineText := s.sourceLine(rel, lineNo)
	if lineText == "" {
		return "", search.ErrNotFound
	}

	// Convert client character (negotiated encoding) to a UTF-8 byte offset.
	byteOff := s.enc.CharToByteOffset(lineText, int(pos.Character))
	token := tokenAt(lineText, byteOff)
	if token == "" {
		return "", search.ErrNotFound
	}

	// a. Definition site: same file, line and name.
	var id string
	err := s.db.QueryRow(
		`SELECT symbol_id FROM symbols WHERE file=? AND line=? AND name=? LIMIT 1`,
		rel, lineNo, token,
	).Scan(&id)
	if err == nil {
		return id, nil
	}

	// b. Reference site: join refs with symbols on the target name.
	err = s.db.QueryRow(
		`SELECT r.to_symbol_id FROM refs r JOIN symbols s ON s.symbol_id=r.to_symbol_id
		 WHERE r.file=? AND r.line=? AND s.name=? LIMIT 1`,
		rel, lineNo, token,
	).Scan(&id)
	if err == nil {
		return id, nil
	}

	// c. Nearest column fallback over all refs on this line.
	rows, err := s.db.Query(
		`SELECT r.to_symbol_id, r.col FROM refs r WHERE r.file=? AND r.line=?`,
		rel, lineNo,
	)
	if err == nil {
		defer rows.Close()
		best := -1
		for rows.Next() {
			var cand string
			var col int
			if rows.Scan(&cand, &col) != nil {
				continue
			}
			dist := col - 1 - byteOff
			if dist < 0 {
				dist = -dist
			}
			if best < 0 || dist < best {
				best = dist
				id = cand
			}
		}
	}
	if id != "" {
		return id, nil
	}
	return "", search.ErrNotFound
}

// tokenAt extracts the identifier containing the given UTF-8 byte offset.
func tokenAt(line string, byteOff int) string {
	if byteOff < 0 || byteOff > len(line) {
		return ""
	}
	// Clamp into the line; if exactly at end, step back.
	if byteOff == len(line) && byteOff > 0 {
		byteOff--
	}
	isIdent := func(r rune) bool {
		return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	// Walk backwards to the start rune.
	start := byteOff
	for start > 0 {
		r, size := decodeLastRune(line[:start])
		if !isIdent(r) {
			break
		}
		start -= size
	}
	// Walk forwards to the end rune.
	end := byteOff
	for end < len(line) {
		r, size := decodeRune(line[end:])
		if !isIdent(r) {
			break
		}
		end += size
	}
	if start == end {
		return ""
	}
	return strings.TrimSpace(line[start:end])
}

func decodeLastRune(s string) (rune, int) {
	for i := len(s) - 1; i >= 0; i-- {
		if !isContinuation(s[i]) {
			r, size := decodeRune(s[i:])
			return r, size
		}
	}
	return 0, 0
}

func isContinuation(b byte) bool { return b&0xC0 == 0x80 }

func decodeRune(s string) (rune, int) {
	for i := 1; i <= len(s); i++ {
		if i == len(s) || !isContinuation(s[i]) {
			r := []rune(s[:i])
			if len(r) > 0 {
				return r[0], i
			}
			return 0, i
		}
	}
	return 0, 0
}

// resolveInput resolves a user-supplied symbol string through the shared
// search resolver, with explicit id/pkg narrowing.
func (s *Server) resolveInput(input, id, pkg string) (string, error) {
	return search.ResolveSymbol(s.db, input, id, pkg)
}
