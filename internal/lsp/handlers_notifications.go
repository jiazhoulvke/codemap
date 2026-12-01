package lsp

import (
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// registerNotifications registers didChange/didSave/didOpen/didClose handlers.
// Per §7 these notifications are intentionally no-ops: codemap-lsp queries the
// disk-backed index and never maintains in-memory document state. Registering
// them prevents glsp from replying -32601 to notifications.
func (s *Server) registerNotifications(h *protocol.Handler) {
	h.TextDocumentDidOpen = func(ctx *glsp.Context, params *protocol.DidOpenTextDocumentParams) error {
		return nil
	}
	h.TextDocumentDidChange = func(ctx *glsp.Context, params *protocol.DidChangeTextDocumentParams) error {
		return nil
	}
	h.TextDocumentDidSave = func(ctx *glsp.Context, params *protocol.DidSaveTextDocumentParams) error {
		return nil
	}
	h.TextDocumentDidClose = func(ctx *glsp.Context, params *protocol.DidCloseTextDocumentParams) error {
		return nil
	}
}
