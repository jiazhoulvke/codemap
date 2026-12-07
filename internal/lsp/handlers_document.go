package lsp

import (
	"database/sql"
	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) registerDocument(h *protocol.Handler) {
	h.TextDocumentDocumentSymbol = s.documentSymbol
	h.TextDocumentHover = s.hover
	h.TextDocumentDefinition = s.definition
}

func (s *Server) documentSymbol(ctx *glsp.Context, params *protocol.DocumentSymbolParams) (any, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	rel := s.cfg.NormalizeRelative(string(params.TextDocument.URI))
	if rel == "" {
		return []protocol.DocumentSymbol{}, nil
	}
	rows, err := s.db.Query(
		`SELECT symbol_id,name,kind,line,col,signature,parent_id FROM symbols WHERE file=? ORDER BY line`,
		rel,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Collect symbols and build id -> index map for parent linking.
	type entry struct {
		sym   core.Symbol
		items []protocol.DocumentSymbol
	}
	entries := make([]entry, 0)
	byID := make(map[string]int)
	for rows.Next() {
		var sym core.Symbol
		var sig, parent sql.NullString
		if err := rows.Scan(&sym.ID, &sym.Name, &sym.Kind, &sym.Line, &sym.Col, &sig, &parent); err != nil {
			return nil, err
		}
		sym.File = rel
		sym.Signature = sig.String
		sym.ParentID = parent.String
		r := s.definitionRange(sym)
		item := protocol.DocumentSymbol{
			Name:           sym.Name,
			Kind:           symbolKind(sym.Kind),
			Range:          r,
			SelectionRange: r,
		}
		byID[sym.ID] = len(entries)
		entries = append(entries, entry{sym: sym, items: []protocol.DocumentSymbol{item}})
	}

	roots := make([]protocol.DocumentSymbol, 0, len(entries))
	for i := range entries {
		p := entries[i].sym.ParentID
		if idx, ok := byID[p]; ok && idx != i {
			entries[idx].items = append(entries[idx].items, entries[i].items...)
			continue
		}
		roots = append(roots, entries[i].items...)
	}
	return roots, nil
}

func (s *Server) hover(ctx *glsp.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	id, err := s.resolveAt(string(params.TextDocument.URI), params.Position)
	if err != nil {
		return nil, nil
	}

	stat := func(rel string) (fileStamp, bool) {
		if rel == "" {
			return fileStamp{}, false
		}
		return statFile(s.absolutePath(rel))
	}
	if cached, ok := s.hoverCache.Get(id, stat); ok {
		return cached, nil
	}

	var sig, qualified, file sql.NullString
	if err := s.db.QueryRow(
		`SELECT signature, qualified, file FROM symbols WHERE symbol_id=?`, id,
	).Scan(&sig, &qualified, &file); err != nil {
		return nil, nil
	}
	content := ""
	if qualified.String != "" {
		content = "`" + qualified.String + "`"
	}
	if sig.String != "" {
		if content != "" {
			content += "\n\n"
		}
		content += "```go\n" + sig.String + "\n```"
	}
	if content == "" {
		return nil, nil
	}
	hover := &protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: content,
		},
	}
	stamp, ok := stat(file.String)
	if ok {
		s.hoverCache.Put(id, hover, file.String, stamp)
	}
	return hover, nil
}

func (s *Server) definition(ctx *glsp.Context, params *protocol.DefinitionParams) (any, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	id, err := s.resolveAt(string(params.TextDocument.URI), params.Position)
	if err != nil {
		return []protocol.Location{}, nil
	}
	var file string
	var line, col int
	if err := s.db.QueryRow(
		`SELECT file,line,col FROM symbols WHERE symbol_id=?`, id,
	).Scan(&file, &line, &col); err != nil {
		// External symbol: no definition row; return empty (§6.5).
		return []protocol.Location{}, nil
	}
	return []protocol.Location{s.definitionLocation(file, line, col, id)}, nil
}

func (s *Server) definitionLocation(file string, line, col int, id string) protocol.Location {
	var sym core.Symbol
	var sig, parent sql.NullString
	if err := s.db.QueryRow(
		`SELECT name,signature,parent_id FROM symbols WHERE symbol_id=?`, id,
	).Scan(&sym.Name, &sig, &parent); err == nil {
		sym.File = file
		sym.Line = line
		sym.Col = col
		return protocol.Location{URI: s.fileURI(file), Range: s.definitionRange(sym)}
	}
	return s.referenceLocation(file, line, col)
}
