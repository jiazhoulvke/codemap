package golang

import (
	"crypto/sha256"
	"encoding/hex"
	"go/types"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

func buildSummary(pkg *packages.Package, root string) core.PackageSummary {
	scope := pkg.Types.Scope()
	parts := make([]string, 0)
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		parts = append(parts, name+" "+types.TypeString(obj.Type(), typeQualifier))
	}
	sort.Strings(parts)
	hash := sha256.Sum256([]byte(strings.Join(parts, "\n")))

	files := make([]string, 0, len(pkg.CompiledGoFiles))
	for _, f := range pkg.CompiledGoFiles {
		files = append(files, core.NormalizePath(root, f))
	}
	sort.Strings(files)

	imports := make([]string, 0, len(pkg.Imports))
	for _, imp := range pkg.Imports {
		imports = append(imports, imp.PkgPath)
	}
	sort.Strings(imports)

	return core.PackageSummary{
		PkgPath:    pkg.PkgPath,
		Files:      files,
		ExportHash: hex.EncodeToString(hash[:]),
		Imports:    imports,
		FileHashes: make(map[string]string),
		IllTyped:   pkg.IllTyped,
	}
}
