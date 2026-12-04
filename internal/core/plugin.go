package core

import "context"

// IndexRequest is the language-neutral request passed to a plugin.
// Pkgs holds affected package identifiers (Go import paths); empty means full.
// Files is a hint only. Config carries build options such as build_tags.
type IndexRequest struct {
	Root   string
	Pkgs   []string
	Files  []string
	Config map[string]string
}

// IndexResult is the language-neutral result returned by a plugin.
// RemovedPkgs lists packages that no longer exist and should be deleted.
type IndexResult struct {
	Packages    []PackageIndex
	RemovedPkgs []string
}

// LanguagePlugin is the extension point for adding a language.
// A plugin indexes whole packages (not single files) because most type
// checkers work at package granularity.
type LanguagePlugin interface {
	Name() string
	Version() string
	Extensions() []string
	Index(ctx context.Context, req IndexRequest) (IndexResult, error)
}

// StreamIndexer is an optional interface for plugins that can emit packages
// one at a time. Large language trees (e.g. node_modules) otherwise require
// holding every package's symbols and references in memory at once; streaming
// lets the caller persist each package immediately and drop it.
type StreamIndexer interface {
	// StreamIndexPaths returns the logical package paths that will be emitted,
	// without extracting symbols. Used to prune ghosts before streaming writes.
	StreamIndexPaths(ctx context.Context, req IndexRequest) ([]string, error)
	StreamIndex(ctx context.Context, req IndexRequest, emit func(PackageIndex) error) error
}
