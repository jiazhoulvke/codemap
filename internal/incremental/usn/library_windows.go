//go:build windows

package usn

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jimbertools/volmgmt/fileref"
	libusn "github.com/jimbertools/volmgmt/usn"
)

// libraryReader implements journalReader via github.com/jimbertools/volmgmt.
// It uses the library only for reading journal records; path resolution uses
// the in-process NtCreateFile(FILE_OPEN_BY_ID) helper (resolveByID) rather
// than the library's MFT.File, which returns wrong $RmMetadata records on
// some systems.
type libraryReader struct{}

func (libraryReader) query(volume string) (*journalState, error) {
	j, err := libusn.NewJournal(`\\.\` + volume)
	if err != nil {
		return nil, mapLibraryError(volume, err)
	}
	defer j.Close()
	data, err := j.Query()
	if err != nil {
		return nil, mapLibraryError(volume, err)
	}
	return &journalState{
		JournalID: fmt.Sprintf("0x%016x", data.JournalID),
		FirstUSN:  uint64(data.FirstUSN),
		NextUSN:   uint64(data.NextUSN),
	}, nil
}

func (libraryReader) readFrom(volume string, startUSN uint64) ([]record, error) {
	j, err := libusn.NewJournal(`\\.\` + volume)
	if err != nil {
		return nil, mapLibraryError(volume, err)
	}
	defer j.Close()

	c, err := j.Cursor(nil, libusn.ReasonAny, nil, nil)
	if err != nil {
		return nil, mapLibraryError(volume, err)
	}
	defer c.Close()
	if _, err := c.Seek(int64(startUSN), io.SeekStart); err != nil {
		return nil, mapLibraryError(volume, err)
	}

	out := make([]record, 0)
	buf := make([]byte, 65536)
	for {
		recs, err := c.Next(buf)
		for _, r := range recs {
			if os.Getenv("CODEMAP_USN_DEBUG") == "1" {
				fmt.Fprintf(os.Stderr, "[usn lib] rec USN=%d file=%q\n", r.USN, r.FileName)
			}
			out = append(out, record{
				USN:       uint64(r.USN),
				FileName:  r.FileName,
				Reason:    uint32(r.Reason),
				FileRef:   libraryIDString(r.FileReferenceNumber),
				ParentRef: libraryIDString(r.ParentFileReferenceNumber),
			})
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, mapLibraryError(volume, err)
		}
	}
	return out, nil
}

func (libraryReader) resolvePath(volume, fileRef string) (string, error) {
	// volmgmt's MFT.File resolves via journal enumeration and returns wrong
	// $RmMetadata records; NtCreateFile(FILE_OPEN_BY_ID) needs privileges we
	// cannot reliably obtain. Delegate path resolution to the reliable fsutil
	// queryFileNameById. Journal reading still uses the library (fast).
	return resolveParentPath(volume, fileRef)
}

func libraryIDString(id fileref.ID) string {
	upper, lower := id.Split()
	if upper == 0 {
		return fmt.Sprintf("0x%016x", uint64(lower))
	}
	return fmt.Sprintf("0x%016x%016x", uint64(upper), uint64(lower))
}

func mapLibraryError(volume string, err error) error {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "access denied") || strings.Contains(msg, "privilege") {
		return fmt.Errorf("access denied reading USN Journal: run codemap from an elevated terminal (Run as Administrator); required when --usn is specified")
	}
	return fmt.Errorf("USN journal on %s: %w", volume, err)
}
