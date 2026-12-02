package php

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
)

// buildSummary produces per-package metadata used for incremental pruning.
// The ExportHash covers every declared name and kind — including constants and
// properties that are recovered by queries and are absent from FactSet. A
// change confined to a function body leaves the hash unchanged, so importers
// are not needlessly reindexed; changing a public constant does change it.
func buildSummary(pkgPath string, files []string, symbols []core.Symbol, illTyped bool) core.PackageSummary {
	parts := make([]string, 0, len(symbols))
	for _, s := range symbols {
		parts = append(parts, s.ID+" "+s.Kind+" "+s.Signature)
	}
	sort.Strings(parts)
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))

	sort.Strings(files)
	return core.PackageSummary{
		PkgPath:    pkgPath,
		Files:      files,
		ExportHash: hex.EncodeToString(h[:]),
		Imports:    []string{},
		FileHashes: make(map[string]string),
		IllTyped:   illTyped,
	}
}
