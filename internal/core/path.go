package core

import (
	"path/filepath"
	"strings"
)

// NormalizePath converts a filesystem path to the canonical stored form:
// relative to root, forward slashes, and (on case-insensitive filesystems)
// lowercased so that case variants map to the same key.
func NormalizePath(root, path string) string {
	p := filepath.ToSlash(path)
	r := filepath.ToSlash(root)

	// Unix-style absolute paths are not IsAbs on Windows, so strip the root
	// prefix directly after normalizing both sides to forward slashes.
	if strings.HasPrefix(p, "/") {
		rest := strings.TrimPrefix(p, "/")
		rootRest := strings.TrimPrefix(r, "/")
		if rootRest != "" && strings.HasPrefix(rest, rootRest) {
			rest = strings.TrimPrefix(strings.TrimPrefix(rest, rootRest), "/")
		}
		p = rest
	} else if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(root, path); err == nil {
			p = filepath.ToSlash(rel)
		}
	}

	p = strings.TrimPrefix(p, "./")
	return strings.ToLower(p)
}
