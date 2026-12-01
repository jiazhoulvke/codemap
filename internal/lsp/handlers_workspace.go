package lsp

import (
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// initializeResult extends the LSP 3.16 InitializeResult with the 3.17
// positionEncoding capability (glsp v0.2.2 has no typed field for it).
type initializeResult struct {
	Capabilities negotiatedCapabilities `json:"capabilities"`
	ServerInfo   struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

type negotiatedCapabilities struct {
	protocol.ServerCapabilities
	PositionEncoding string `json:"positionEncoding"`
}

func (s *Server) registerWorkspace(h *protocol.Handler) {
	h.WorkspaceSymbol = s.workspaceSymbol
}

func (s *Server) initialize(ctx *glsp.Context, params *protocol.InitializeParams) (any, error) {
	s.logger = NewLogger(ctx)

	// Resolve root/index from initialize params when not explicitly set.
	var roots []string
	if params.WorkspaceFolders != nil {
		for _, f := range params.WorkspaceFolders {
			roots = append(roots, f.URI)
		}
	}
	rootURI := ""
	if params.RootURI != nil {
		rootURI = string(*params.RootURI)
	}
	s.cfg.ApplyInitialize(rootURI, roots, s.explicitR, s.explicitI)

	// Open the index now that the final root/index path is known. This is
	// intentionally deferred from Run(): the editor's rootUri determines
	// which project's .codemap/index.db we query.
	s.mu.Lock()
	if s.db == nil {
		db, err := OpenIndex(s.cfg)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		s.db = db
	}
	s.mu.Unlock()

	// Negotiate position encoding (§6.8).
	encodings := parseClientEncodings(ctx.Params)
	kind := s.enc.Negotiate(encodings)
	s.logger.Info("position encoding negotiated: %s; root=%s index=%s", kind, s.cfg.Root, s.cfg.IndexPath)

	result := initializeResult{}
	result.Capabilities.ServerCapabilities = protocol.ServerCapabilities{
		// textDocumentSync is intentionally omitted: codemap-lsp does not
		// maintain in-memory documents (§7).
		HoverProvider:           true,
		DefinitionProvider:      true,
		ReferencesProvider:      true,
		ImplementationProvider:  true,
		DocumentSymbolProvider:  true,
		WorkspaceSymbolProvider: true,
		CallHierarchyProvider:   true,
	}
	result.Capabilities.PositionEncoding = string(kind)
	result.ServerInfo.Name = "codemap-lsp"
	result.ServerInfo.Version = "0.1.0"
	return result, nil
}

func (s *Server) initialized(ctx *glsp.Context, params *protocol.InitializedParams) error {
	s.logger = NewLogger(ctx)
	s.startAutoUpdate()
	s.startMonitor()
	return nil
}

func (s *Server) shutdown(ctx *glsp.Context) error {
	s.cancelMonitor()
	s.cancelAutoUpdate()
	return nil
}

func (s *Server) exit(ctx *glsp.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	return nil
}

func (s *Server) workspaceSymbol(ctx *glsp.Context, params *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	query := params.Query
	limit := 100
	var symbols []core.Symbol
	var err error
	if query == "" || strings.ContainsAny(query, " \t") {
		symbols, err = search.SearchFuzzy(s.db, query, false, "", limit)
	} else {
		symbols, err = search.SearchByFTS(s.db, query, false, "", limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]protocol.SymbolInformation, 0, len(symbols))
	for _, sym := range symbols {
		out = append(out, s.symbolInformation(sym))
	}
	return out, nil
}
