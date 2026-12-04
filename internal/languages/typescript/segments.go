package typescript

import (
	"os"

	gotreesitter "github.com/odvcencio/gotreesitter"
)

// segment is one parseable unit: a whole source file, or one <script> block
// of a .vue SFC with byte offsets into the whole file.
type segment struct {
	data       []byte
	lang       *gotreesitter.Language
	gk         grammarKind
	fullStarts []int
	offset     uint32
}

// forEachSegment parses file and invokes fn once per parseable segment. The
// tree and data are released/dropped as soon as fn returns, so callers never
// retain a whole project's ASTs in memory at once.
//
// For non-Vue files there is exactly one segment (offset 0). For .vue files
// there is one segment per <script> block with offsets into the whole SFC;
// files without a script block still produce a single empty pass so callers
// can record the file (e.g. in Summary.Files).
func forEachSegment(root, file string, fn func(rel string, seg segment, tree *gotreesitter.Tree, facts gotreesitter.FactSet)) {
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	rel := relativeTo(root, file)

	run := func(segData []byte, gk grammarKind, starts []int, offset uint32) {
		lang := languageOf(gk)
		tree, err := gotreesitter.NewParser(lang).Parse(segData)
		if err != nil || tree == nil {
			return
		}
		defer tree.Release()
		program, err := newFactProgram(lang, gk)
		if err != nil {
			return
		}
		facts := program.Extract(tree)
		fn(rel, segment{data: segData, lang: lang, gk: gk, fullStarts: starts, offset: offset}, tree, facts)
	}

	if languageFor(file) == grammarVue {
		blocks, ok := vueScriptBlocks(data)
		if !ok {
			return
		}
		// A SFC with no script block still needs a file entry; callers detect
		// this via len(blocks)==0 and the rel path passed to fn.
		if len(blocks) == 0 {
			// Non-nil empty data marks "file parsed, no script block" so
			// callers can still record the file in Summary.Files.
			fn(rel, segment{data: []byte{}}, nil, gotreesitter.FactSet{})
			return
		}
		starts := lineStarts(data)
		for _, block := range blocks {
			run(data[block.Start:block.End], grammarForVueLang(block.Lang), starts, block.Start)
		}
		return
	}

	gk := languageFor(file)
	run(data, gk, lineStarts(data), 0)
}
