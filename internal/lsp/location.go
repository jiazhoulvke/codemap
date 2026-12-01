package lsp

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// symbolKind maps codemap's language-neutral kind to LSP SymbolKind.
// No language-specific logic is allowed here (§3.5).
func symbolKind(kind string) protocol.SymbolKind {
	switch kind {
	case "function":
		return protocol.SymbolKindFunction
	case "method":
		return protocol.SymbolKindMethod
	case "interface":
		return protocol.SymbolKindInterface
	case "struct", "type":
		return protocol.SymbolKindStruct
	case "field":
		return protocol.SymbolKindField
	case "variable":
		return protocol.SymbolKindVariable
	case "constant":
		return protocol.SymbolKindConstant
	default:
		return protocol.SymbolKindObject
	}
}

// absolutePath resolves a root-relative slash path to an absolute path.
func (s *Server) absolutePath(rel string) string {
	if rel == "" {
		return ""
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Join(filepath.FromSlash(s.cfg.Root), filepath.FromSlash(rel))
}

// fileURI builds a file:// URI from a root-relative path.
func (s *Server) fileURI(rel string) string {
	abs := s.absolutePath(rel)
	if abs == "" {
		return ""
	}
	return "file:///" + filepath.ToSlash(strings.TrimPrefix(abs, "/"))
}

// sourceLine reads one line (1-based) from a root-relative source file.
// The file is read on demand and never cached (§3.3).
func (s *Server) sourceLine(rel string, line int) string {
	if line < 1 || rel == "" {
		return ""
	}
	data, err := os.ReadFile(s.absolutePath(rel))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if line > len(lines) {
		return ""
	}
	return strings.TrimSuffix(lines[line-1], "\r")
}

// definitionRange returns the LSP range covering a symbol's name. The index
// stores the declaration start column (token.Pos, e.g. the `func` keyword),
// so we locate the name by searching the source line (§3.3).
func (s *Server) definitionRange(sym core.Symbol) protocol.Range {
	lineText := s.sourceLine(sym.File, sym.Line)
	startByte := sym.Col - 1 // 1-based DB column -> 0-based byte offset
	ch := s.enc.ByteOffsetToChar(lineText, startByte)
	if idx := strings.Index(lineText[startByte:], sym.Name); idx >= 0 {
		ch = s.enc.ByteOffsetToChar(lineText, startByte+idx)
	}
	endByte := startByte + len(sym.Name)
	if idx := strings.Index(lineText[startByte:], sym.Name); idx >= 0 {
		endByte = startByte + idx + len(sym.Name)
	}
	if endByte > len(lineText) {
		endByte = len(lineText)
	}
	endCh := s.enc.ByteOffsetToChar(lineText, endByte)
	l := uint32(sym.Line - 1)
	return protocol.Range{
		Start: protocol.Position{Line: l, Character: uint32(ch)},
		End:   protocol.Position{Line: l, Character: uint32(endCh)},
	}
}

// symbolInformation converts a core.Symbol to an LSP SymbolInformation.
func (s *Server) symbolInformation(sym core.Symbol) protocol.SymbolInformation {
	r := s.definitionRange(sym)
	return protocol.SymbolInformation{
		Name: sym.Name,
		Kind: symbolKind(sym.Kind),
		Location: protocol.Location{
			URI:   s.fileURI(sym.File),
			Range: r,
		},
	}
}

// referenceLocation builds a Location for a reference site. Codemap stores
// the expression start column; the LSP character is derived by looking at the
// source line and the negotiated encoding.
func (s *Server) referenceLocation(file string, line, col int) protocol.Location {
	lineText := s.sourceLine(file, line)
	startByte := col - 1
	ch := s.enc.ByteOffsetToChar(lineText, startByte)
	return protocol.Location{
		URI: s.fileURI(file),
		Range: protocol.Range{
			Start: protocol.Position{Line: uint32(line - 1), Character: uint32(ch)},
			End:   protocol.Position{Line: uint32(line - 1), Character: uint32(ch + 1)},
		},
	}
}

// referenceRange builds a name range for a symbol at a known position,
// searching the source line for name when available (used by call hierarchy).
func (s *Server) referenceRange(file string, line, col int, name string) protocol.Range {
	lineText := s.sourceLine(file, line)
	startByte := col - 1
	ch := s.enc.ByteOffsetToChar(lineText, startByte)
	endByte := startByte + 1
	if name != "" && startByte >= 0 && startByte <= len(lineText) {
		if idx := strings.Index(lineText[startByte:], name); idx >= 0 {
			ch = s.enc.ByteOffsetToChar(lineText, startByte+idx)
			endByte = startByte + idx + len(name)
		}
	}
	if endByte > len(lineText) {
		endByte = len(lineText)
	}
	return protocol.Range{
		Start: protocol.Position{Line: uint32(line - 1), Character: uint32(ch)},
		End:   protocol.Position{Line: uint32(line - 1), Character: uint32(s.enc.ByteOffsetToChar(lineText, endByte))},
	}
}
