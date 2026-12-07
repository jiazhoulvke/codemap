package lsp

import (
	"context"
	"database/sql"
	"fmt"
	"sync"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
	glspserver "github.com/tliron/glsp/server"
)

// Server bundles the LSP protocol handler, the read-only DB connection and
// lifecycle state.
type Server struct {
	cfg           *Config
	db            *sql.DB
	handler       *protocol.Handler
	glsp          *glspserver.Server
	logger        *Logger
	enc           *Encoding
	hoverCache    *hoverCache
	mu            sync.Mutex
	stopOnce      sync.Once
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	monitorCancel context.CancelFunc
	monitorWg     sync.WaitGroup
	autoDone      chan struct{}
	explicitR     bool
	explicitI     bool
}

// Run starts the stdio LSP server. It blocks until the client exits.
func Run(cfg *Config, explicitRoot, explicitIndex bool) error {
	// The index path may be derived from the LSP initialize params (rootUri).
	// Open the database only after initialize has resolved the final root, so
	// the connection always points at the project the editor actually opened.
	s := &Server{
		cfg:        cfg,
		logger:     NewLogger(nil),
		enc:        NewEncoding(),
		hoverCache: newHoverCache(cfg.HoverCacheSize, cfg.HoverCacheTTL),
		explicitR:  explicitRoot,
		explicitI:  explicitIndex,
	}
	s.handler = s.newHandler()
	s.glsp = glspserver.NewServer(s.handler, "codemap-lsp", false)
	err := s.glsp.RunStdio()
	s.mu.Lock()
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	s.mu.Unlock()
	return err
}

// newHandler registers all supported LSP methods.
func (s *Server) newHandler() *protocol.Handler {
	h := &protocol.Handler{
		Initialize:  s.initialize,
		Initialized: s.initialized,
		Shutdown:    s.shutdown,
		Exit:        s.exit,
	}
	s.registerWorkspace(h)
	s.registerDocument(h)
	s.registerNavigation(h)
	s.registerNotifications(h)
	return h
}

// checkReady returns an error when the server has been shut down.
func (s *Server) checkReady() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return fmt.Errorf("lsp: server is shutting down")
	}
	return nil
}

// notifyError sends a window/showMessage error to the client.
func (s *Server) notifyError(ctx *glsp.Context, msg string) {
	if ctx != nil && ctx.Notify != nil {
		ctx.Notify("window/showMessage", protocol.ShowMessageParams{
			Type:    protocol.MessageTypeError,
			Message: msg,
		})
	}
}

// str is a small helper for pointers to strings.
func str(s string) *string { return &s }
