package python

import (
	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/odvcencio/gotreesitter/grammars/python"
)

// language returns the Python grammar. We use the standalone subpackage (same
// pattern as the PHP plugin) so the external scanner is registered via init().
func language() *gotreesitter.Language { return python.Language() }

// newFactProgram compiles the extractor for Python declarations and signatures.
//
// Both bit flags are required: grammars.DeclarationRules(python) has no
// module-level function_definition rule, so top-level `def` statements are
// only emitted by SignatureRules (row("function", nil, false)). Opening only
// FactDeclarations would silently drop every top-level function.
//
// The LangEntry.Name must be exactly "python" — it is the lookup key for the
// grammar-owned rule tables; a mismatch makes gate validation return empty
// rules (0 symbols, no error).
func newFactProgram(lang *gotreesitter.Language) (*gotreesitter.FactProgram, error) {
	entry := grammars.LangEntry{Name: "python", Language: func() *gotreesitter.Language { return lang }}
	return gotreesitter.NewFactProgramWithOptions(lang,
		gotreesitter.FactDeclarations|gotreesitter.FactSignatures,
		gotreesitter.WithDeclarationRules(grammars.DeclarationRules(entry)),
		gotreesitter.WithSignatureRules(grammars.SignatureRules(entry)),
	)
}
