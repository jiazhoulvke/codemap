package typescript

import (
	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/odvcencio/gotreesitter/grammars/javascript"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
)

type grammarKind int

const (
	grammarTS grammarKind = iota
	grammarTSX
	grammarJS
	grammarVue
)

func languageOf(k grammarKind) *gotreesitter.Language {
	switch k {
	case grammarTSX:
		return tsx.Language()
	case grammarJS:
		return javascript.Language()
	case grammarVue:
		return grammars.VueLanguage()
	default:
		return typescript.Language()
	}
}

// newFactProgram compiles a reusable extractor for one language. Declarations
// and signatures are enough for syntax-level symbols and method sets.
func newFactProgram(lang *gotreesitter.Language, k grammarKind) (*gotreesitter.FactProgram, error) {
	name := "typescript"
	switch k {
	case grammarTSX:
		name = "tsx"
	case grammarJS:
		name = "javascript"
	}
	entry := grammars.LangEntry{Name: name, Language: func() *gotreesitter.Language { return lang }}
	return gotreesitter.NewFactProgramWithOptions(lang,
		gotreesitter.FactDeclarations|gotreesitter.FactSignatures,
		gotreesitter.WithDeclarationRules(grammars.DeclarationRules(entry)),
		gotreesitter.WithSignatureRules(grammars.SignatureRules(entry)),
	)
}
