package lsp

import (
	"fmt"
	"os"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// Logger sends LSP window/logMessage notifications and mirrors them to stderr.
// stdout is reserved exclusively for JSON-RPC frames (§6.7).
type Logger struct {
	ctx *glsp.Context
}

// NewLogger creates a logger bound to a request context (may be nil).
func NewLogger(ctx *glsp.Context) *Logger {
	return &Logger{ctx: ctx}
}

func (l *Logger) log(t protocol.MessageType, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stderr, "codemap-lsp: %s\n", msg)
	if l != nil && l.ctx != nil && l.ctx.Notify != nil {
		l.ctx.Notify("window/logMessage", protocol.LogMessageParams{
			Type:    t,
			Message: msg,
		})
	}
}

// Info logs an informational message.
func (l *Logger) Info(format string, args ...any) { l.log(protocol.MessageTypeInfo, format, args...) }

// Warn logs a warning message.
func (l *Logger) Warn(format string, args ...any) {
	l.log(protocol.MessageTypeWarning, format, args...)
}

// Error logs an error message.
func (l *Logger) Error(format string, args ...any) { l.log(protocol.MessageTypeError, format, args...) }
