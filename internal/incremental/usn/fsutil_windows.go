//go:build windows

package usn

// Journal records are read in-process via DeviceIoControl (journal_windows.go).
// This file only resolves a FileRef to a path via fsutil queryFileNameById,
// whose output needs locale-aware decoding.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// decodeFsutil converts locally-encoded fsutil output to UTF-8. On a Chinese
// Windows the output is GBK; on English systems it is ASCII. UTF-16LE is also
// handled (with or without BOM).
func decodeFsutil(b []byte) string {
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		return string(b[3:])
	}
	if bytes.HasPrefix(b, []byte{0xFF, 0xFE}) {
		return decodeUTF16LE(b[2:])
	}
	if looksUTF16LE(b) {
		return decodeUTF16LE(b)
	}
	if validUTF8(b) {
		return string(b)
	}
	out, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

func looksUTF16LE(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	nul := 0
	limit := len(b)
	if limit > 128 {
		limit = 128
	}
	for i := 1; i < limit; i += 2 {
		if b[i] == 0 {
			nul++
		}
	}
	return nul*2 >= limit/2
}

func decodeUTF16LE(b []byte) string {
	runes := make([]rune, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		runes = append(runes, rune(b[i])|rune(b[i+1])<<8)
	}
	return string(runes)
}

func validUTF8(b []byte) bool {
	for i := 0; i < len(b); {
		if b[i] < 0x80 {
			i++
			continue
		}
		n := 0
		switch {
		case b[i]&0xE0 == 0xC0:
			n = 2
		case b[i]&0xF0 == 0xE0:
			n = 3
		case b[i]&0xF8 == 0xF0:
			n = 4
		default:
			return false
		}
		if i+n > len(b) {
			return false
		}
		for j := 1; j < n; j++ {
			if b[i+j]&0xC0 != 0x80 {
				return false
			}
		}
		i += n
	}
	return true
}

func runFsutil(args ...string) ([]byte, error) {
	cmd := exec.Command("fsutil", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if os.Getenv("CODEMAP_USN_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "[usn debug] fsutil %s\n", strings.Join(args, " "))
	}
	if err := cmd.Run(); err != nil {
		if os.Getenv("CODEMAP_USN_DEBUG") == "1" {
			fmt.Fprintf(os.Stderr, "[usn debug] stderr=%q stdout=%q err=%v\n", decodeFsutil(stderr.Bytes()), decodeFsutil(stdout.Bytes()), err)
		}
		out := decodeFsutil(stderr.Bytes())
		if strings.TrimSpace(out) == "" {
			out = decodeFsutil(stdout.Bytes())
		}
		lower := strings.ToLower(out)
		if strings.Contains(out, "拒绝访问") || strings.Contains(lower, "access is denied") || strings.Contains(lower, "access denied") {
			return nil, fmt.Errorf("access denied reading USN Journal: run codemap from an elevated terminal (Run as Administrator); required when --usn is specified")
		}
		return nil, fmt.Errorf("fsutil %s failed: %s: %w", strings.Join(args, " "), strings.TrimSpace(out), err)
	}
	return stdout.Bytes(), nil
}

// resolveParentPath resolves a FileRef to a full path via fsutil, stripping
// the \\?\ prefix that queryFileNameById emits.
func resolveParentPath(volume, fileRef string) (string, error) {
	out, err := runFsutil("file", "queryFileNameById", volume, fileRef)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(decodeFsutil(out))
	if idx := strings.Index(text, `\\?\`); idx >= 0 {
		text = text[idx:]
		if end := strings.IndexAny(text, " \t\r\n"); end > 0 {
			text = text[:end]
		}
		return text, nil
	}
	return "", fmt.Errorf("cannot resolve parent FileRef %s: unexpected fsutil output: %s", fileRef, text)
}
