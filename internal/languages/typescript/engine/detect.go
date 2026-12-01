package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Detect finds the project's tsserver.js and its TypeScript version. Returns
// empty strings when no local TypeScript installation is available.
func Detect(root string) (tsserverPath string, version string) {
	path := filepath.Join(root, "node_modules", "typescript", "lib", "tsserver.js")
	if _, err := os.Stat(path); err != nil {
		return "", ""
	}
	data, err := os.ReadFile(filepath.Join(root, "node_modules", "typescript", "package.json"))
	if err == nil {
		var pkg struct{ Version string }
		if json.Unmarshal(data, &pkg) == nil {
			version = pkg.Version
		}
	}
	return filepath.ToSlash(path), version
}

// SupportsLSP reports whether tsc --lsp is available (TypeScript >= 7).
// TS 7's semantic server uses standard LSP instead of tsserver.js.
func SupportsLSP(version string) bool {
	major, err := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	return err == nil && major >= 7
}
