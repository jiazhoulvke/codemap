//go:build windows

package usn

// This file implements journal reading directly via DeviceIoControl. The
// structures and ioctl codes follow the USN journal format documented by
// Microsoft (USN_RECORD_V2/V3, FSCTL_QUERY_USN_JOURNAL, FSCTL_READ_USN_JOURNAL)
// and mirror the approach used by github.com/jimbertools/volmgmt/usn (MIT).
// See docs/THIRD_PARTY_NOTICES.md for attribution.

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlQueryUSNJournal = 0x900F4 // CTL_CODE(FILE_DEVICE_FILE_SYSTEM, 61, METHOD_BUFFERED, FILE_ANY_ACCESS)
	fsctlReadUSNJournal  = 0x900BB // CTL_CODE(FILE_DEVICE_FILE_SYSTEM, 46, METHOD_NEITHER, FILE_ANY_ACCESS)
)

// rawJournalData is the output of FSCTL_QUERY_USN_JOURNAL (USN_JOURNAL_DATA_V0).
type rawJournalData struct {
	JournalID       uint64
	FirstUSN        int64
	NextUSN         int64
	LowestValidUSN  int64
	MaxUSN          int64
	MaximumSize     uint64
	AllocationDelta uint64
}

// rawReadOptions is the input to FSCTL_READ_USN_JOURNAL (READ_USN_JOURNAL_DATA_V0).
type rawReadOptions struct {
	StartUSN          int64
	ReasonMask        uint32
	ReturnOnlyOnClose uint32
	Timeout           int64
	BytesToWaitFor    uint64
	JournalID         uint64
}

type rawRecordHeader struct {
	RecordLength uint32
	MajorVersion uint16
	MinorVersion uint16
}

// rawRecordV2 is USN_RECORD_V2 (56 bytes including header and trailing padding).
type rawRecordV2 struct {
	rawRecordHeader
	FileReferenceNumber       int64
	ParentFileReferenceNumber int64
	USN                       int64
	TimeStamp                 windows.Filetime
	Reason                    uint32
	SourceInfo                uint32
	SecurityID                uint32
	FileAttributes            uint32
	FileNameLength            uint16
	FileNameOffset            uint16
	_                         uint16
}

// rawRecordV3 differs only in 128-bit file reference numbers (60 bytes).
type rawRecordV3 struct {
	rawRecordHeader
	FileReferenceNumber       [16]byte
	ParentFileReferenceNumber [16]byte
	USN                       int64
	TimeStamp                 windows.Filetime
	Reason                    uint32
	SourceInfo                uint32
	SecurityID                uint32
	FileAttributes            uint32
	FileNameLength            uint16
	FileNameOffset            uint16
	_                         uint16
}

const (
	rawRecordV2Size = 56
	rawRecordV3Size = 60
)

// openVolume opens a read handle on a volume (e.g. "D:"). Requires elevation.
func openVolume(volume string) (syscall.Handle, error) {
	return syscall.CreateFile(
		syscall.StringToUTF16Ptr(`\\.\`+volume),
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil, syscall.OPEN_EXISTING, 0, 0,
	)
}

func queryJournal(volume string) (*journalState, error) {
	h, err := openVolume(volume)
	if err != nil {
		return nil, mapUSNError(volume, err)
	}
	defer syscall.CloseHandle(h)

	var data rawJournalData
	var length uint32
	err = syscall.DeviceIoControl(h, fsctlQueryUSNJournal, nil, 0,
		(*byte)(unsafe.Pointer(&data)), uint32(unsafe.Sizeof(data)), &length, nil)
	if err != nil {
		return nil, mapUSNError(volume, err)
	}
	return &journalState{
		JournalID: fmt.Sprintf("0x%016x", data.JournalID),
		FirstUSN:  uint64(data.FirstUSN),
		NextUSN:   uint64(data.NextUSN),
	}, nil
}

func readJournal(volume string, startUSN uint64) ([]record, error) {
	h, err := openVolume(volume)
	if err != nil {
		return nil, mapUSNError(volume, err)
	}
	defer syscall.CloseHandle(h)

	journalID, err := queryJournalID(h)
	if err != nil {
		return nil, mapUSNError(volume, err)
	}

	opts := rawReadOptions{
		StartUSN:   int64(startUSN),
		ReasonMask: 0xFFFFFFFF, // USN_REASON_* — all reasons
		JournalID:  journalID,
	}
	buf := make([]byte, 65536)
	out := make([]record, 0)
	for {
		var length uint32
		err = syscall.DeviceIoControl(h, fsctlReadUSNJournal,
			(*byte)(unsafe.Pointer(&opts)), uint32(unsafe.Sizeof(opts)),
			&buf[0], uint32(len(buf)), &length, nil)
		if err != nil {
			return nil, mapUSNError(volume, err)
		}
		if length < 8 {
			break
		}
		next := int64(binary.LittleEndian.Uint64(buf[:8]))
		if next == opts.StartUSN || length == 8 {
			break
		}
		opts.StartUSN = next

		recs, err := parseRecords(buf[8:length])
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	return out, nil
}

func queryJournalID(h syscall.Handle) (uint64, error) {
	var data rawJournalData
	var length uint32
	err := syscall.DeviceIoControl(h, fsctlQueryUSNJournal, nil, 0,
		(*byte)(unsafe.Pointer(&data)), uint32(unsafe.Sizeof(data)), &length, nil)
	return data.JournalID, err
}

func parseRecords(buf []byte) ([]record, error) {
	out := make([]record, 0)
	for len(buf) >= rawRecordV2Size {
		hdr := (*rawRecordHeader)(unsafe.Pointer(&buf[0]))
		if hdr.RecordLength == 0 || int(hdr.RecordLength) > len(buf) {
			break
		}
		if hdr.RecordLength < rawRecordV2Size {
			break
		}
		var fr, pr string
		var usn uint64
		var reason uint32
		var nameOffset, nameLength uint16
		switch hdr.MajorVersion {
		case 2:
			r := (*rawRecordV2)(unsafe.Pointer(&buf[0]))
			fr = fmt.Sprintf("0x%016x", uint64(r.FileReferenceNumber))
			pr = fmt.Sprintf("0x%016x", uint64(r.ParentFileReferenceNumber))
			usn, reason = uint64(r.USN), r.Reason
			nameOffset, nameLength = r.FileNameOffset, r.FileNameLength
		case 3:
			r := (*rawRecordV3)(unsafe.Pointer(&buf[0]))
			fr = fmt.Sprintf("0x%016x", binary.LittleEndian.Uint64(r.FileReferenceNumber[:8]))
			pr = fmt.Sprintf("0x%016x", binary.LittleEndian.Uint64(r.ParentFileReferenceNumber[:8]))
			usn, reason = uint64(r.USN), r.Reason
			nameOffset, nameLength = r.FileNameOffset, r.FileNameLength
		default:
			// Unknown version: skip this record to stay forward-compatible.
			buf = buf[hdr.RecordLength:]
			continue
		}
		name := ""
		if int(nameOffset)+int(nameLength) <= len(buf) {
			name = utf16BytesToString(buf[nameOffset : nameOffset+nameLength])
		}
		out = append(out, record{USN: usn, FileName: name, Reason: reason, FileRef: fr, ParentRef: pr})
		buf = buf[hdr.RecordLength:]
	}
	return out, nil
}

func utf16BytesToString(b []byte) string {
	if len(b)%2 != 0 {
		b = b[:len(b)-1]
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}

func mapUSNError(volume string, err error) error {
	if err == io.EOF {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "access denied") || strings.Contains(msg, "privilege") || strings.Contains(msg, "拒绝访问") {
		return fmt.Errorf("access denied reading USN Journal: run codemap from an elevated terminal (Run as Administrator); required when --usn is specified")
	}
	return fmt.Errorf("USN journal on %s: %w", volume, err)
}

// resolveParentPath lives in fsutil_windows.go: path resolution uses fsutil's
// queryFileNameById, which is reliable where the library's MFT traversal is not.
