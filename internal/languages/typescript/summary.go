package typescript

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// buildSummary produces the per-package metadata used for incremental pruning.
// ExportHash covers exported declaration names and shapes; changing an
// implementation detail without changing exports does not propagate to
// importers.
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
