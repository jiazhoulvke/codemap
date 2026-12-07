package usn

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// USN reason flags (see USN_REASON_* in winioctl.h).
const (
	ReasonDataOverwrite   = 0x00000001
	ReasonDataExtend      = 0x00000002
	ReasonDataTruncation  = 0x00000004
	ReasonBasicInfoChange = 0x00000008
	ReasonRenameOldName   = 0x00000010
	ReasonRenameNewName   = 0x00000020
	ReasonFileCreate      = 0x00000100
	ReasonFileDelete      = 0x00000200
	ReasonClose           = 0x80000000
)

// meaningfulMask are the reason bits that represent a change relevant to an
// index. CLOSE, SECURITY_CHANGE, HARD_LINK_CHANGE etc. are noise.
const meaningfulMask = ReasonDataOverwrite | ReasonDataExtend | ReasonDataTruncation |
	ReasonRenameOldName | ReasonRenameNewName | ReasonFileCreate | ReasonFileDelete

// record is one parsed row from `fsutil usn readJournal ... csv`.
type record struct {
	USN       uint64
	FileName  string
	Reason    uint32
	FileRef   string // raw 32-hex-digit id as emitted by fsutil
	ParentRef string
	FullPath  string // pre-resolved path from library Filer (optional)
}

// contentChanged reports whether the record represents a meaningful change.
func (r record) contentChanged() bool { return r.Reason&meaningfulMask != 0 }

func (r record) isDelete() bool { return r.Reason&ReasonFileDelete != 0 }
func (r record) isCreate() bool {
	return r.Reason&ReasonFileCreate != 0 || r.Reason&ReasonRenameNewName != 0
}
func (r record) isRenameOld() bool { return r.Reason&ReasonRenameOldName != 0 }

// parseCSV parses fsutil CSV output. Column layout (verified 2026-12-04):
//
//	0 USN, 1 FileName, 2 (unused), 3 Reason hex, 4 Reason description,
//	5 timestamp, 6 attr hex, 7 attr description, 8 FileRef, 9 ParentFileRef,
//	10 source info, 11 security desc, 12-14 misc, 15 record length
//
// fsutil may emit a UTF-8 BOM and the text is locale-encoded; callers pass a
// reader that has already normalized encoding.
func parseCSV(r io.Reader) ([]record, error) {
	cr := csv.NewReader(bufio.NewReaderSize(r, 64*1024))
	cr.FieldsPerRecord = -1 // fsutil adds trailing empty fields in some versions
	cr.LazyQuotes = true
	out := make([]record, 0)
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(row) < 10 {
			continue
		}
		usn, err := strconv.ParseUint(strings.TrimSpace(row[0]), 10, 64)
		if err != nil {
			// Header or malformed row; skip rather than fail the whole scan.
			continue
		}
		reason, ok := parseHexUint32(row[3])
		if !ok {
			continue
		}
		out = append(out, record{
			USN:       usn,
			FileName:  row[1],
			Reason:    reason,
			FileRef:   normalizeFileRef(row[8]),
			ParentRef: normalizeFileRef(row[9]),
		})
	}
	return out, nil
}

func parseHexUint32(s string) (uint32, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	v, err := strconv.ParseUint(s, 16, 32)
	return uint32(v), err == nil
}

// normalizeFileRef turns the 32-hex-digit (128-bit) id emitted by fsutil into
// the 0x-prefixed form accepted by `fsutil file queryFileNameById`.
func normalizeFileRef(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Keep the full value; fsutil accepts the 128-bit literal with 0x prefix.
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return s
	}
	return "0x" + strings.ToLower(s)
}

// lastUSN returns the highest USN from a record list (0 when empty).
func lastUSN(records []record) uint64 {
	var max uint64
	for _, r := range records {
		if r.USN > max {
			max = r.USN
		}
	}
	return max
}

var _ = fmt.Sprintf
