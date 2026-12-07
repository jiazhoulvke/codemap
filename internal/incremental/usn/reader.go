package usn

import (
	"os"
	"strings"
)

// journalReader abstracts the two USN journal backends: the built-in fsutil
// command (default) and the github.com/jimbertools/volmgmt library.
type journalReader interface {
	query(volume string) (*journalState, error)
	readFrom(volume string, startUSN uint64) ([]record, error)
	resolvePath(volume, fileRef string) (string, error)
}

var impl = func() string {
	if v := os.Getenv("CODEMAP_USN_IMPL"); v != "" {
		return strings.ToLower(v)
	}
	return "fsutil"
}()

func activeReader() journalReader {
	if impl == "library" {
		return libraryReader{}
	}
	return fsutilReader{}
}
