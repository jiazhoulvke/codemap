package php

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	gotreesitter "github.com/odvcencio/gotreesitter"
)

// buildSummary produces per-package metadata used for incremental pruning.
// ExportHash covers top-level declaration names and shapes; a change confined
// to a function body does not invalidate importers.
func buildSummary(pkgPath string, files []string, facts []gotreesitter.FactSet, illTyped bool) core.PackageSummary {
	parts := make([]string, 0)
	for _, fs := range facts {
		for _, d := range fs.Declarations {
			if d.Container != "" {
				continue
			}
			parts = append(parts, d.Name+" "+d.Kind+" "+d.Shape)
		}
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
