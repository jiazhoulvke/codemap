package lsp

import (
	"database/sql"
	"encoding/json"

	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) registerNavigation(h *protocol.Handler) {
	h.TextDocumentReferences = s.references
	h.TextDocumentImplementation = s.implementation
	h.TextDocumentPrepareCallHierarchy = s.prepareCallHierarchy
	h.CallHierarchyIncomingCalls = s.incomingCalls
}

// callHierarchyData is carried in CallHierarchyItem.data between prepare and
// incomingCalls so we never need to re-resolve the cursor (§6.3).
type callHierarchyData struct {
	SymbolID string `json:"symbolId"`
}

func (s *Server) references(ctx *glsp.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	id, err := s.resolveAt(string(params.TextDocument.URI), params.Position)
	if err != nil {
		return []protocol.Location{}, nil
	}
	refs, err := search.FindReferences(s.db, id, true)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Location, 0, len(refs))
	for _, r := range refs {
		if !params.Context.IncludeDeclaration && r.Role == "definition" {
			continue
		}
		out = append(out, s.referenceLocation(r.File, r.Line, r.Col))
	}
	return out, nil
}

func (s *Server) implementation(ctx *glsp.Context, params *protocol.ImplementationParams) (any, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	id, err := s.resolveAt(string(params.TextDocument.URI), params.Position)
	if err != nil {
		return []protocol.Location{}, nil
	}
	ids, err := search.FindImplementations(s.db, id)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Location, 0, len(ids))
	for _, impl := range ids {
		var file string
		var line, col int
		if err := s.db.QueryRow(`SELECT file,line,col FROM symbols WHERE symbol_id=?`, impl).Scan(&file, &line, &col); err != nil {
			continue
		}
		out = append(out, s.definitionLocation(file, line, col, impl))
	}
	return out, nil
}

func (s *Server) callHierarchyItem(id string) (protocol.CallHierarchyItem, error) {
	var file, name, kind string
	var line, col int
	var sig sql.NullString
	if err := s.db.QueryRow(
		`SELECT file,name,kind,line,col,signature FROM symbols WHERE symbol_id=?`, id,
	).Scan(&file, &name, &kind, &line, &col, &sig); err != nil {
		return protocol.CallHierarchyItem{}, err
	}
	r := s.referenceRange(file, line, col, name)
	data, _ := json.Marshal(callHierarchyData{SymbolID: id})
	detail := sig.String
	return protocol.CallHierarchyItem{
		Name:           name,
		Kind:           symbolKind(kind),
		Detail:         &detail,
		URI:            protocol.DocumentUri(s.fileURI(file)),
		Range:          r,
		SelectionRange: r,
		Data:           json.RawMessage(data),
	}, nil
}

func (s *Server) prepareCallHierarchy(ctx *glsp.Context, params *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	id, err := s.resolveAt(string(params.TextDocument.URI), params.Position)
	if err != nil {
		return []protocol.CallHierarchyItem{}, nil
	}
	item, err := s.callHierarchyItem(id)
	if err != nil {
		return []protocol.CallHierarchyItem{}, nil
	}
	return []protocol.CallHierarchyItem{item}, nil
}

func (s *Server) incomingCalls(ctx *glsp.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	var data callHierarchyData
	raw, _ := json.Marshal(params.Item.Data)
	if err := json.Unmarshal(raw, &data); err != nil || data.SymbolID == "" {
		return []protocol.CallHierarchyIncomingCall{}, nil
	}
	callers, err := search.FindCallers(s.db, data.SymbolID)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.CallHierarchyIncomingCall, 0, len(callers))
	for _, c := range callers {
		from, err := s.callHierarchyItem(c.FromSymbolID)
		if err != nil {
			// Caller may be an external/unindexed symbol; skip it.
			continue
		}
		out = append(out, protocol.CallHierarchyIncomingCall{
			From:       from,
			FromRanges: []protocol.Range{s.referenceRange(c.File, c.Line, c.Col, "")},
		})
	}
	return out, nil
}
