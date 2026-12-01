// Package export produces a SCIP index from the codemap SQLite index.
package export

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/sourcegraph/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

// symbolFromID converts a codemap symbol ID into a SCIP symbol string.
// codemap IDs are already scheme-like (go:pkgpath#Name); SCIP requires its
// own grammar, so we map them into a deterministic, parseable scheme.
func symbolFromID(id string) string {
	lang, pkg, name, ok := core.ParseID(id)
	if !ok {
		return "codemap unknown " + id
	}
	// SCIP identifiers disallow spaces and some punctuation; normalize the
	// name portion to identifiers while keeping it unique and stable.
	name = strings.NewReplacer(".", "::", "#", "::", "/", "::").Replace(name)
	return fmt.Sprintf("codemap %s %s %s", lang, sanitize(pkg), name)
}

func sanitize(s string) string {
	return strings.NewReplacer(" ", "_", "#", "_", ":", "_").Replace(s)
}

// sourceLines caches the raw source lines of files referenced by the index.
// Export is an offline operation, so reading source files is acceptable and
// lets us produce exact end-character positions without storing EndCol in
// the database.
type sourceLines struct {
	root  string
	cache map[string][][]byte
}

func newSourceLines(root string) *sourceLines {
	return &sourceLines{root: root, cache: make(map[string][][]byte)}
}

func (s *sourceLines) get(relFile string) [][]byte {
	if lines, ok := s.cache[relFile]; ok {
		return lines
	}
	data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(relFile)))
	if err != nil {
		s.cache[relFile] = nil
		return nil
	}
	// Split preserving the byte length of each line (CRLF is kept as-is).
	raw := strings.Split(string(data), "\n")
	lines := make([][]byte, len(raw))
	for i, line := range raw {
		lines[i] = []byte(strings.TrimSuffix(line, "\r"))
	}
	s.cache[relFile] = lines
	return lines
}

// lineEndChar returns the byte length of a 1-based source line, i.e. the
// exclusive end character on that line under UTF8CodeUnitOffsetFromLineStart.
func lineEndChar(lines [][]byte, line int) int {
	if line <= 0 || line > len(lines) {
		return 0
	}
	return len(lines[line-1])
}

// definitionRange builds a valid SCIP range for a symbol definition from the
// stored declaration span (1-based Line/Col/EndLine). SCIP requires either
// three elements [startLine, startChar, endChar] for single-line ranges, or
// four elements [startLine, startChar, endLine, endChar] for multi-line ones.
func definitionRange(src *sourceLines, file string, line, col, endLine int, name string) []int32 {
	startLine := int32(line - 1)
	startChar := int32(col - 1)
	end := int32(endLine - 1)

	lines := src.get(file)
	endChar := int32(lineEndChar(lines, endLine))
	// Fall back to the name length when the source file is unavailable.
	if endChar <= 0 {
		endChar = startChar + int32(len(name))
	}

	if end == startLine {
		// Single line: three elements, third is endCharacter.
		if endChar <= startChar {
			endChar = startChar + int32(len(name))
		}
		return []int32{startLine, startChar, endChar}
	}
	// Multi-line: four elements.
	return []int32{startLine, startChar, end, endChar}
}

// referenceRange builds a single-character SCIP range for a reference
// occurrence. Col is 1-based, so the 0-based [startChar, endChar] pair is
// [col-1, col].
func referenceRange(line, col int) []int32 {
	startLine := int32(line - 1)
	startChar := int32(col - 1)
	return []int32{startLine, startChar, startChar + 1}
}

// ExportSCIP reads the index database and returns a serialized SCIP index.
func ExportSCIP(db *sql.DB, projectRoot string) ([]byte, error) {
	index := &scip.Index{
		Metadata: &scip.Metadata{
			Version:              scip.ProtocolVersion_UnspecifiedProtocolVersion,
			ProjectRoot:          "file://" + filepathToSlash(projectRoot),
			ToolInfo:             &scip.ToolInfo{Name: "codemap", Version: "0.1.0"},
			TextDocumentEncoding: scip.TextEncoding_UTF8,
		},
		Documents: make([]*scip.Document, 0),
	}
	src := newSourceLines(projectRoot)

	rows, err := db.Query(
		`SELECT symbol_id,name,qualified,kind,language,file,line,col,end_line,signature,parent_id,exported FROM symbols ORDER BY file,symbol_id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	docs := make(map[string]*scip.Document)
	for rows.Next() {
		var s core.Symbol
		var exported int
		var sig, parent sql.NullString
		if err := rows.Scan(&s.ID, &s.Name, &s.Qualified, &s.Kind, &s.Language, &s.File,
			&s.Line, &s.Col, &s.EndLine, &sig, &parent, &exported); err != nil {
			return nil, err
		}
		s.Signature, s.ParentID = sig.String, parent.String
		doc := docs[s.File]
		if doc == nil {
			doc = &scip.Document{
				RelativePath:     s.File,
				Language:         s.Language,
				PositionEncoding: scip.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
				Occurrences:      make([]*scip.Occurrence, 0),
				Symbols:          make([]*scip.SymbolInformation, 0),
			}
			docs[s.File] = doc
		}
		sym := symbolFromID(s.ID)
		doc.Occurrences = append(doc.Occurrences, &scip.Occurrence{
			Range:       definitionRange(src, s.File, s.Line, s.Col, s.EndLine, s.Name),
			Symbol:      sym,
			SymbolRoles: int32(scip.SymbolRole_Definition),
		})
		doc.Symbols = append(doc.Symbols, &scip.SymbolInformation{
			Symbol:        sym,
			DisplayName:   s.Name,
			Kind:          scipKind(s.Kind),
			Documentation: []string{s.Signature},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Reference occurrences.
	refRows, err := db.Query(`SELECT to_symbol_id,file,line,col,kind,role FROM refs ORDER BY file,line,col`)
	if err != nil {
		return nil, err
	}
	defer refRows.Close()
	for refRows.Next() {
		var toID, file, kind, role string
		var line, col int
		if err := refRows.Scan(&toID, &file, &line, &col, &kind, &role); err != nil {
			return nil, err
		}
		doc := docs[file]
		if doc == nil {
			continue
		}
		roles := int32(scip.SymbolRole_ReadAccess)
		if kind == "call" {
			roles |= int32(scip.SymbolRole_ForwardDefinition)
		}
		doc.Occurrences = append(doc.Occurrences, &scip.Occurrence{
			Range:       referenceRange(line, col),
			Symbol:      symbolFromID(toID),
			SymbolRoles: roles,
		})
	}
	if err := refRows.Err(); err != nil {
		return nil, err
	}

	files := make([]string, 0, len(docs))
	for f := range docs {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		index.Documents = append(index.Documents, docs[f])
	}
	return proto.Marshal(index)
}

func scipKind(kind string) scip.SymbolInformation_Kind {
	switch kind {
	case "function":
		return scip.SymbolInformation_Function
	case "method":
		return scip.SymbolInformation_Method
	case "type", "struct", "interface":
		return scip.SymbolInformation_Class
	case "field":
		return scip.SymbolInformation_Field
	case "variable":
		return scip.SymbolInformation_Variable
	case "constant":
		return scip.SymbolInformation_Constant
	default:
		return scip.SymbolInformation_UnspecifiedKind
	}
}

func filepathToSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}
