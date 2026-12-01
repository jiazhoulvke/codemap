// Package engine provides external semantic engines for the JS/TS plugin.
// There is no Go-importable TypeScript semantic library; precision is added
// by driving tsserver (TS <= 6) as a child process.
package engine

// Location is a 1-based file/line/offset position (tsserver convention).
type Location struct {
	File   string
	Line   int
	Offset int
}

// Definition result: a location for the resolved symbol.
type Definition struct {
	File   string
	Line   int
	Offset int
}

// Engine is the subset of semantic queries the indexer needs.
type Engine interface {
	Open(file string, content string) error
	Definition(loc Location) ([]Definition, error)
	Close() error
}
