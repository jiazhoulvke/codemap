package python

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// buildSummary produces per-package metadata used for incremental pruning.
// The ExportHash covers every declared name, kind and signature (the caller
// passes SignatureFact text in parts), so changing a public function's
// signature propagates to importers while body-only edits do not.
func buildSummary(pkgPath string, files []string, parts []string, imports []string, illTyped bool) core.PackageSummary {
	sort.Strings(parts)
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))

	sort.Strings(files)
	sort.Strings(imports)
	return core.PackageSummary{
		PkgPath:    pkgPath,
		Files:      files,
		ExportHash: hex.EncodeToString(h[:]),
		Imports:    imports,
		FileHashes: make(map[string]string),
		IllTyped:   illTyped,
	}
}
