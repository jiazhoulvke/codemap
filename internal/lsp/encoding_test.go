package lsp

import "testing"

// TestEncodingRoundTrip covers P1-13: ASCII, CJK and emoji must round-trip
// consistently in both utf-8 and utf-16 encodings (§6.8).
func TestEncodingRoundTrip(t *testing.T) {
	line := "func Π欧拉(_ int) {} // 😀 done"
	cases := []struct {
		name string
		enc  EncodingKind
	}{
		{"utf-8", EncodingUTF8},
		{"utf-16", EncodingUTF16},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &Encoding{kind: tc.enc}
			// Only rune boundaries are valid cursor positions: a UTF-16 code
			// unit cannot address the middle of a multi-byte UTF-8 rune.
			for byteOff := 0; byteOff <= len(line); byteOff++ {
				if byteOff < len(line) && isContinuation(line[byteOff]) {
					continue
				}
				ch := e.ByteOffsetToChar(line, byteOff)
				back := e.CharToByteOffset(line, ch)
				if back != byteOff {
					t.Fatalf("roundtrip at byte %d: ch=%d back=%d", byteOff, ch, back)
				}
			}
		})
	}
}

// TestNegotiate confirms the §6.8 selection rule.
func TestNegotiate(t *testing.T) {
	e := NewEncoding()
	if got := e.Negotiate([]string{"utf-8", "utf-16"}); got != EncodingUTF8 {
		t.Fatalf("with utf-8: %s", got)
	}
	if got := e.Negotiate([]string{"utf-16"}); got != EncodingUTF16 {
		t.Fatalf("without utf-8: %s", got)
	}
	if got := e.Negotiate(nil); got != EncodingUTF16 {
		t.Fatalf("no list: %s", got)
	}
}

// TestParseClientEncodings confirms extraction from raw initialize params.
func TestParseClientEncodings(t *testing.T) {
	raw := []byte(`{"capabilities":{"general":{"positionEncodings":["utf-8","utf-16"]}}}`)
	got := parseClientEncodings(raw)
	if len(got) != 2 || got[0] != "utf-8" {
		t.Fatalf("got %v", got)
	}
}
