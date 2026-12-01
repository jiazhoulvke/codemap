package lsp

import (
	"encoding/json"
	"strings"
	"unicode/utf16"
)

// EncodingKind is the position encoding negotiated with the client.
type EncodingKind string

const (
	EncodingUTF8  EncodingKind = "utf-8"
	EncodingUTF16 EncodingKind = "utf-16"
)

// Encoding holds the negotiated position encoding for the current session.
type Encoding struct {
	kind EncodingKind
}

// NewEncoding creates an Encoding defaulting to LSP's mandated utf-16.
func NewEncoding() *Encoding {
	return &Encoding{kind: EncodingUTF16}
}

// Kind returns the negotiated encoding.
func (e *Encoding) Kind() EncodingKind { return e.kind }

// String implements fmt.Stringer.
func (e *Encoding) String() string { return string(e.kind) }

// parseClientEncodings extracts capabilities.general.positionEncodings from
// the raw initialize params. glsp v0.2.2 targets LSP 3.16 and has no typed
// field for this 3.17 capability, so we read it from the raw JSON.
func parseClientEncodings(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var envelope struct {
		Capabilities struct {
			General struct {
				PositionEncodings []string `json:"positionEncodings"`
			} `json:"general"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil
	}
	return envelope.Capabilities.General.PositionEncodings
}

// Negotiate selects the encoding from the client's declared list.
// UTF-8 is preferred when the client supports it; otherwise fall back to
// utf-16 (the LSP default). Note: the client list is preference-ordered; we
// deliberately accept utf-8 anywhere in the list because codemap's native
// positions are UTF-8 byte offsets, which is the most accurate path.
func (e *Encoding) Negotiate(clientEncodings []string) EncodingKind {
	for _, enc := range clientEncodings {
		if strings.EqualFold(enc, string(EncodingUTF8)) {
			e.kind = EncodingUTF8
			return e.kind
		}
	}
	e.kind = EncodingUTF16
	return e.kind
}

// ByteOffsetToChar converts a 0-based UTF-8 byte offset in line to a 0-based
// character offset in the negotiated encoding. The line must be the raw
// source line without its line terminator.
func (e *Encoding) ByteOffsetToChar(line string, byteOffset int) int {
	if byteOffset <= 0 {
		return 0
	}
	if byteOffset > len(line) {
		byteOffset = len(line)
	}
	if e.kind == EncodingUTF8 {
		return byteOffset
	}
	prefix := line[:byteOffset]
	return len(utf16.Encode([]rune(prefix)))
}

// CharToByteOffset converts a 0-based character offset in the negotiated
// encoding to a 0-based UTF-8 byte offset in line.
func (e *Encoding) CharToByteOffset(line string, charOffset int) int {
	if charOffset <= 0 {
		return 0
	}
	if e.kind == EncodingUTF8 {
		if charOffset > len(line) {
			return len(line)
		}
		return charOffset
	}
	// Walk runes accumulating UTF-16 units until we reach charOffset.
	units := 0
	for i, r := range line {
		if units >= charOffset {
			return i
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		if units > charOffset {
			// Character in the middle of a surrogate pair: return the start.
			return i
		}
	}
	return len(line)
}
