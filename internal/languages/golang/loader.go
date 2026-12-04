package golang

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"runtime"
	"sort"
	"strconv"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

// maxAutoWorkers bounds the automatic worker count. Extraction is CPU-bound
// and mostly GIL-free, but too many workers increase GC pressure; 4 is a safe
// default for typical workstations.
const maxAutoWorkers = 4

func loadMode(indexDeps bool) packages.LoadMode {
	mode := packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
		packages.NeedImports | packages.NeedTypes |
		packages.NeedSyntax | packages.NeedTypesInfo
	if indexDeps {
		// NeedDeps asks go/packages to parse and type-check every dependency
		// from source (GOROOT/src plus the module cache), which is required to
		// index their symbols, references and method sets. Without it only
		// export data is available and dependencies cannot be indexed.
		mode |= packages.NeedDeps
	}
	return mode
}

// wantsIndexDeps reports whether dependency packages should be indexed.
// Config always carries an explicit "true"/"false" from analyze, but callers
// constructing IndexRequest directly may omit it; in that case we default to
// the CLI default (index dependencies) rather than silently disabling them.
func wantsIndexDeps(req core.IndexRequest) bool {
	if skipDeps(req) {
		return false
	}
	raw, ok := req.Config["index_deps"]
	if !ok || raw == "" {
		return true
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return true
	}
	return v
}

// depDepthLimit returns the maximum import-graph distance from a workspace
// package that may be indexed. Workspace packages are depth 0, their direct
// imports depth 1, and so on. Missing/invalid values use the CLI default (10).
func depDepthLimit(req core.IndexRequest) int {
	raw, ok := req.Config["dep_depth"]
	if !ok || raw == "" {
		return config.DefaultDepDepth
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return config.DefaultDepDepth
	}
	return n
}

// skipDeps is set by the incremental path: dependency data is already in the
// database and only changes when go.mod/go.sum change (which triggers a full
// rebuild). Re-extracting the entire closure on every incremental run is the
// dominant cost of an otherwise small update.
func skipDeps(req core.IndexRequest) bool {
	v, err := strconv.ParseBool(req.Config["skip_deps"])
	return err == nil && v
}

func baseConfig(req core.IndexRequest, ctx context.Context) *packages.Config {
	tags := req.Config["build_tags"]
	return &packages.Config{
		Mode:       loadMode(wantsIndexDeps(req)),
		Dir:        req.Root,
		Tests:      false,
		BuildFlags: []string{"-tags=" + tags},
		Context:    ctx,
		// Skip ast.Object resolution (Ident.Obj / ast.File.Scope) and comment
		// nodes. Neither go/types nor this plugin uses them: go/types builds
		// its own Info.Defs/Uses, and the plugin never reads Doc/Comments.
		// This trims a meaningful amount of AST allocation per source file.
		ParseFile: func(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
			return parser.ParseFile(fset, filename, src, parser.AllErrors|parser.SkipObjectResolution)
		},
	}
}

// workerCount resolves --jobs into a concrete worker count.
// jobs<=0 means automatic: min(GOMAXPROCS, maxAutoWorkers), never more than
// the number of units, and at least one.
func workerCount(jobs, units int) int {
	if units <= 0 {
		return 0
	}
	if jobs <= 0 {
		jobs = runtime.GOMAXPROCS(0)
		if jobs > maxAutoWorkers {
			jobs = maxAutoWorkers
		}
	}
	if jobs > units {
		jobs = units
	}
	if jobs < 1 {
		jobs = 1
	}
	return jobs
}

func parseJobs(req core.IndexRequest) int {
	n, err := strconv.Atoi(req.Config["jobs"])
	if err != nil || n < 0 {
		return 0 // automatic
	}
	return n
}

// loadPackages loads exactly the requested packages in a single go/packages
// call. Full index uses ./..., incremental uses the affected package IDs
// (never falls back to ./...). A single call means one `go list` invocation;
// batching used to run one per batch (7 total here) and dominated runtime.
func loadPackages(ctx context.Context, req core.IndexRequest) ([]*packages.Package, error) {
	cfg := baseConfig(req, ctx)
	patterns := append([]string(nil), req.Pkgs...)
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	sort.Strings(patterns)

	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, err
	}
	// Deterministic order regardless of go list's internal ordering.
	sort.SliceStable(pkgs, func(i, j int) bool { return pkgs[i].PkgPath < pkgs[j].PkgPath })
	return pkgs, nil
}
