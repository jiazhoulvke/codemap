//go:build windows

package usn

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

type journalState struct {
	JournalID    string
	FirstUSN     uint64
	NextUSN      uint64
	VolumeSerial string
}

var (
	reJournalID = regexp.MustCompile(`(?i)Usn\s*日志\s*ID\s*:\s*(0x[0-9a-f]+)`)
	reFirstUSN  = regexp.MustCompile(`(?i)第一个\s*Usn\s*:\s*(0x[0-9a-f]+)`)
	reNextUSN   = regexp.MustCompile(`(?i)下一个\s*Usn\s*:\s*(0x[0-9a-f]+)`)
)

// decodeFsutil converts locally-encoded fsutil output to UTF-8. On a Chinese
// Windows the CSV reason descriptions are GBK; on English systems it is ASCII.
func decodeFsutil(b []byte) string {
	// UTF-8 BOM is already valid UTF-8.
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		return string(b[3:])
	}
	// fsutil writes UTF-16LE (with or without BOM) on many Chinese Windows
	// systems. Heuristic: every other byte is NUL in ASCII-heavy output.
	if bytes.HasPrefix(b, []byte{0xFF, 0xFE}) {
		return decodeUTF16LE(b[2:])
	}
	if looksUTF16LE(b) {
		return decodeUTF16LE(b)
	}
	// Try UTF-8 first; if invalid, treat as GBK.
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
	// Sample up to 64 bytes at odd indices.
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

func queryJournal(volume string) (*journalState, error) {
	out, err := runFsutil("usn", "queryjournal", volume)
	if err != nil {
		return nil, err
	}
	text := decodeFsutil(out)
	if strings.Contains(text, "不是 NTFS") || strings.Contains(strings.ToLower(text), "not an ntfs") {
		return nil, fmt.Errorf("--usn requires an NTFS volume; %s is not NTFS", volume)
	}
	id := reJournalID.FindStringSubmatch(text)
	first := reFirstUSN.FindStringSubmatch(text)
	next := reNextUSN.FindStringSubmatch(text)
	if id == nil || first == nil || next == nil {
		return nil, fmt.Errorf("USN Journal not enabled on %s. Enable it with: fsutil usn createjournal m=<size> a=<delta> %s (admin required)", volume, volume)
	}
	parse := func(s string) uint64 {
		v, _ := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 64)
		return v
	}
	return &journalState{
		JournalID: id[1],
		FirstUSN:  parse(first[1]),
		NextUSN:   parse(next[1]),
	}, nil
}

func readJournal(volume string, startUSN uint64) ([]record, error) {
	out, err := runFsutil("usn", "readJournal", volume,
		fmt.Sprintf("startUsn=%d", startUSN), "csv")
	if err != nil {
		return nil, err
	}
	text := decodeFsutil(out)
	return parseCSV(strings.NewReader(text))
}

// resolveParentPath resolves a FileRef to a full path via fsutil, stripping
// the \\?\ prefix that queryFileNameById emits.
func resolveParentPath(volume, fileRef string) (string, error) {
	out, err := runFsutil("file", "queryFileNameById", volume, fileRef)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(decodeFsutil(out))
	// Output: "此文件的随机链接名称为 \\?\C:\..." or English equivalent.
	if idx := strings.Index(text, `\\?\`); idx >= 0 {
		text = text[idx:]
		// Take the first whitespace-delimited token after the prefix.
		if end := strings.IndexAny(text, " \t\r\n"); end > 0 {
			text = text[:end]
		}
		return text, nil
	}
	return "", fmt.Errorf("cannot resolve parent FileRef %s: unexpected fsutil output: %s", fileRef, text)
}
