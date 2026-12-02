package typescript

import (
	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// vueScriptBlock is one <script> block inside a .vue single-file component.
// Offsets are byte positions in the whole file; lang is the optional lang
// attribute value ("ts"/"tsx"/"js"/"jsx") or "" when absent.
type vueScriptBlock struct {
	Start uint32
	End   uint32
	Lang  string
	Setup bool
}

// vueScriptBlocks locates every <script> block in an SFC via the built-in Vue
// grammar. The grammar exposes script contents as raw_text (it does not parse
// the JS/TS inside), so this gives us exact byte ranges to feed to the TS/JS
// grammar. A file with no <script> returns an empty slice.
func vueScriptBlocks(src []byte) []vueScriptBlock {
	lang := grammars.VueLanguage()
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil || tree == nil {
		return nil
	}
	defer tree.Release()

	scripts, err := gotreesitter.NewQuery("(script_element) @script", lang)
	if err != nil {
		return nil
	}
	attrs, err := gotreesitter.NewQuery(`(attribute (attribute_name) @attr (quoted_attribute_value (attribute_value) @val))`, lang)
	if err != nil {
		return nil
	}
	code, err := gotreesitter.NewQuery("(script_element (raw_text) @code)", lang)
	if err != nil {
		return nil
	}

	cursor := scripts.Exec(tree.RootNode(), lang, src)
	blocks := make([]vueScriptBlock, 0, 2)
	for {
		match, ok := cursor.NextMatch()
		if !ok {
			break
		}
		node := match.Captures[0].Node
		block := vueScriptBlock{Start: node.StartByte(), End: node.EndByte()}

		// Queries scoped to this element return only its own attributes; a
		// document-wide query would interleave attributes from multiple blocks.
		ac := attrs.Exec(node, lang, src)
		for {
			am, ok := ac.NextMatch()
			if !ok {
				break
			}
			for _, cap := range am.Captures {
				if cap.Name == "attr" && string(cap.Node.Text(src)) == "lang" {
					// The value is the next capture in this match.
					for _, vcap := range am.Captures {
						if vcap.Name == "val" {
							block.Lang = string(vcap.Node.Text(src))
						}
					}
				} else if cap.Name == "attr" && string(cap.Node.Text(src)) == "setup" {
					block.Setup = true
				}
			}
		}

		cc := code.Exec(node, lang, src)
		for {
			cm, ok := cc.NextMatch()
			if !ok {
				break
			}
			for _, cap := range cm.Captures {
				if cap.Name == "code" && cap.Node.EndByte() > cap.Node.StartByte() {
					block.Start = cap.Node.StartByte()
					block.End = cap.Node.EndByte()
					blocks = append(blocks, block)
				}
			}
		}
	}
	return blocks
}

// grammarForVueLang maps a script lang attribute to the grammar used to parse
// its contents. TypeScript is the default when no lang is given.
func grammarForVueLang(lang string) grammarKind {
	switch lang {
	case "js", "jsx", "javascript":
		return grammarJS
	case "tsx":
		return grammarTSX
	default:
		return grammarTS
	}
}
