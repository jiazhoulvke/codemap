package typescript

import (
	"fmt"
	"github.com/jiazhoulvke/codemap/internal/core"
	"github.com/jiazhoulvke/codemap/internal/languages/typescript/engine"
	"os"
	"path/filepath"
)

// refineReferences uses tsserver to drop syntax-level candidate references
// whose definition resolves to a different file than the target symbol.
// It is intentionally best-effort: any engine failure falls back to the
// unrefined candidates, so indexing never depends on Node being installed.
func refineReferences(root, pkgPath string, files []string, refs []core.Reference, symbols []core.Symbol) ([]core.Reference, error) {
	path, version := engine.Detect(root)
	if path == "" || engine.SupportsLSP(version) {
		return refs, nil // TS7 needs the LSP backend (P3); skip for now
	}
	srv, err := engine.Start(path, root)
	if err != nil {
		return refs, fmt.Errorf("tsserver start: %w", err)
	}
	defer srv.Close()
	_ = srv.Configure(2048)

	contents := make(map[string]string, len(files))
	for _, f := range files {
		// tsserver does not understand .vue (it needs Volar's virtual-file
		// mapping). Opening those files yields useless definitions and their
		// refs are kept as syntax candidates below.
		if isVueFile(f) {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		abs := filepath.ToSlash(f)
		contents[abs] = string(b)
		if err := srv.Open(abs, string(b)); err != nil {
			return refs, err
		}
	}

	// symbolFile maps ID to the relative file path of the symbol definition.
	symbolFile := make(map[string]string, len(symbols))
	for _, s := range symbols {
		symbolFile[s.ID] = s.File
	}

	kept := make([]core.Reference, 0, len(refs))
	const maxChecked = 500
	checked := 0
	for i, r := range refs {
		if isVueFile(r.File) || isInNodeModules(r.File) {
			// Keep syntax candidates for .vue and dependency files without
			// consuming the tsserver check budget; a large dependency tree
			// would otherwise starve real workspace refs.
			kept = append(kept, r)
			continue
		}
		abs := filepath.ToSlash(filepath.Join(root, filepath.FromSlash(r.File)))
		if _, ok := contents[abs]; !ok {
			kept = append(kept, r)
			continue
		}
		if checked >= maxChecked {
			// Cap reached: keep all remaining candidates verbatim.
			kept = appendRemaining(kept, refs, i)
			break
		}
		checked++
		defs, err := srv.Definition(engine.Location{File: abs, Line: r.Line, Offset: r.Col})
		if err != nil || len(defs) == 0 {
			// Cannot resolve: keep the candidate rather than lose a true edge.
			kept = append(kept, r)
			continue
		}
		want := symbolFile[r.ToSymbolID]
		matched := false
		for _, d := range defs {
			rel, err := filepath.Rel(root, d.File)
			if err != nil {
				continue
			}
			if filepath.ToSlash(rel) == want {
				matched = true
				break
			}
		}
		if matched {
			kept = append(kept, r)
		}
	}
	return kept, nil
}

// appendRemaining appends refs[from:] without re-checking them. Kept as a
// helper so the cap boundary can be tested without a live tsserver.
func appendRemaining(kept []core.Reference, refs []core.Reference, from int) []core.Reference {
	if from < 0 {
		from = 0
	}
	if from > len(refs) {
		from = len(refs)
	}
	return append(kept, refs[from:]...)
}
