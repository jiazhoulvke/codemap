package php

import (
	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/php"
)

// declarationRules are custom facts because grammars.DeclarationRules has no
// PHP entry (only python/javascript/go). The main package re-exports
// DeclarationRule as an alias to an internal type with exported fields, so we
// can describe PHP declaration shapes ourselves.
//
// Deliberately omitted: ContainerPath / ContainerNameField. Adding either to
// a rule makes the gate validation silently drop the whole rule (verified by
// probing). Method containers are instead recovered in symbols.go by walking
// Parent() from each method_declaration to its owning class/interface/trait.
// Constants are recovered with a separate tree-sitter query because
// const_element's name is an unbound named child, invisible to rules.
var declarationRules = []gotreesitter.DeclarationRule{
	{NodeType: "function_definition", Kind: "function", NameField: "name", NameNodeType: "name"},
	{NodeType: "class_declaration", Kind: "type", NameField: "name", NameNodeType: "name", Shape: "class"},
	{NodeType: "interface_declaration", Kind: "type", NameField: "name", NameNodeType: "name", Shape: "interface"},
	{NodeType: "trait_declaration", Kind: "type", NameField: "name", NameNodeType: "name", Shape: "trait"},
	{NodeType: "method_declaration", Kind: "method", NameField: "name", NameNodeType: "name"},
	{NodeType: "property_element", Kind: "property", NameField: "name", NameNodeType: "variable_name"},
}

func language() *gotreesitter.Language { return php.Language() }

// newFactProgram compiles the extractor used for PHP declarations.
func newFactProgram(lang *gotreesitter.Language) (*gotreesitter.FactProgram, error) {
	return gotreesitter.NewFactProgramWithOptions(lang,
		gotreesitter.FactDeclarations,
		gotreesitter.WithDeclarationRules(declarationRules),
	)
}
