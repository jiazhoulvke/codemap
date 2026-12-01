// Package core defines language-neutral data models and plugin contracts.
// It intentionally has no dependency on any concrete language AST or type
// representation so that the index format stays portable across languages.
package core

// Symbol is a language-neutral description of a named code entity.
type Symbol struct {
	ID        string
	Name      string
	Qualified string
	Kind      string // function/method/type/interface/struct/field/variable/constant
	Language  string
	File      string // relative to root, forward slashes
	Line      int
	Col       int
	EndLine   int
	Signature string
	ParentID  string
	Exported  bool
}

// Reference records one occurrence where one symbol refers to another.
// FromSymbolID is the enclosing function (or variable for package-level
// initializers) and may be empty. It is the basis for callers queries.
type Reference struct {
	FromSymbolID string
	ToSymbolID   string
	File         string
	Line         int
	Col          int
	Kind         string // use/import/call
	Role         string // definition/read/write
}

// Method is one method of a method set. Fingerprint is a normalized
// "(params)(results)" string; Sum is a fast checksum of name+fingerprint.
type Method struct {
	Name        string
	Fingerprint string
	Sum         uint32
}

// MethodSet is the method set of a named type or interface.
// Tricky marks generic types that need structural unification.
type MethodSet struct {
	TypeSymbolID string
	IsInterface  bool
	Tricky       bool
	Methods      []Method
}

// Import records a package-level import edge.
type Import struct {
	FromPkg string
	ToPkg   string
	File    string
}

// PackageSummary is the per-package metadata used for incremental pruning.
type PackageSummary struct {
	PkgPath    string
	Files      []string
	ExportHash string
	Imports    []string
	FileHashes map[string]string
	IllTyped   bool
}

// PackageIndex is the complete result of indexing one package.
// External marks a dependency-only entry that carries method sets for an
// out-of-workspace package. Such entries must not create a packages/files row
// (they have no source files in the workspace) — only their method sets are
// persisted, so they remain queryable without polluting the workspace package
// set.
type PackageIndex struct {
	PkgPath    string
	Symbols    []Symbol
	References []Reference
	MethodSets []MethodSet
	Summary    PackageSummary
	External   bool
}
