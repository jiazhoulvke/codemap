# AGENTS.md

This file provides guidance to CodeBuddy Code when working with code in this repository.

## Commands

```bash
go build ./...                              # build all packages
go build -o codemap ./cmd/codemap           # build the CLI binary
go test ./...                               # run all tests
go test ./internal/search -run TestFTSQuote # run one test in one package
go test ./... -list .                       # list all tests
gofmt -l internal cmd                       # format check (CI uses gofmt -l .)
go vet ./...                                # vet
go mod tidy                                 # sync dependencies
```

CI equivalent (`.github/workflows/ci.yml`): JSON-validate `docs/TASKS.json` and `docs/LSP_TASKS.json`, `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test ./...`.

Local CLI smoke test (the index is a normal file; use a scratch path):

```bash
go run ./cmd/codemap index /path/to/repo --index-path /tmp/codemap-test.db --full
go run ./cmd/codemap status --index-path /tmp/codemap-test.db
go run ./cmd/codemap search SomeName --index-path /tmp/codemap-test.db --json
```

## Architecture

Language-neutral core with four plugins: Go (full semantics via `go/types`), TypeScript/JavaScript incl. `.vue` (syntax layer + optional tsserver precision), PHP (syntax layer via gotreesitter), and Python (syntax layer via gotreesitter grammar-owned rules). CLI entry is `cmd/codemap/main.go`, which blank-imports plugins so their `init()` registers them.

- `internal/core` — models (`Symbol`, `Reference`, `MethodSet`, `PackageSummary`, `PackageIndex`), `LanguagePlugin` interface, registry, name-based symbol IDs, path normalization. No language-specific types are exposed.
- `internal/languages/golang` — first plugin. `packages.Load` → `go/types` → neutral model: symbols, references (with enclosing-function `FromSymbolID`), method sets (including pointer receivers), export hashes, position encoding.
- `internal/storage` — SQLite schema (embedded via `go:embed`), versioned migrations, `WritePackages`/`PrunePackages`/`DeletePackage`, read-only connection pool. Pure-Go driver (`modernc.org/sqlite`); no cgo.
- `internal/incremental` — mtime+size fast path → SHA-256 → dirty packages; high-water mark from index start time; manifest hash reconciliation; import reverse graph for pruning. Skips out-of-workspace dependency files; hashes local `replace` targets (`manifest_local_replaces` + fingerprint cache) so edits/deletions there trigger a full rebuild.
- `internal/analyze` — orchestrates full vs incremental indexing and config metadata.
- `internal/search` — FTS5 dual-table router (trigram for ≥3 chars, unicode61 auxiliary for 1–2), REGEXP, fzf-style fuzzy scoring, symbol resolution with ambiguity handling, implements subset matching.
- `internal/export` — SCIP protobuf export (`github.com/scip-code/scip/bindings/go/scip`).
- `internal/config` — viper with flag > env (`CODEMAP_*`) > `.codemap.yaml` > default. `index_deps` defaults true; `--no-index-deps=<bool>` is the explicit inverse of `--index-deps`.
- `internal/cmd` — cobra commands: `index/monitor/status/search/refs/callers/impls/maintenance/export-scip`.
- `internal/monitor` — fsnotify-based workspace watcher (Windows: `ReadDirectoryChangesW` with `bWatchSubtree=TRUE`, single root handle, no admin rights; NTFS USN Journal deliberately rejected — volume-wide, needs elevation). 3-second debounce; only `.go`/`go.mod`/`go.sum`/`go.work`; overflow → full rebuild; `Options.RunIndex` is injectable. Used by both `codemap monitor` and codemap-lsp's default background watcher. See `docs/MONITOR.md`.
- `internal/lsp` — read-only LSP server (`cmd/codemap-lsp`) built on `glsp`. Root/index derived from `initialize`'s `rootUri`; DB opened after `initialize`, not at startup. Provides definition/references/implementation/symbols/hover/call hierarchy; no completion/diagnostics. Flags: `--index-path`, `--root`, `--auto-update`, `--monitor` (default true), `--debounce` (3s); env `CODEMAP_MONITOR`, `CODEMAP_DEBOUNCE`. See `docs/CODEMAP_LSP_PLAN.md`.

Index flow: files → change detection → affected packages → plugin → transactionally write DB → advance watermark. Query flow: resolve symbol → read-only SQLite → Go-side filtering/ranking → text or `--json`.

Database tables: `metadata`, `files`, `packages`, `symbols` (+ two FTS5 tables and AI/AD/AU triggers), `refs`, `method_sets`, `index_state`. One DB corresponds to one build configuration; changing tags/tool/Go version/plugin set triggers a full rebuild.

Symbol IDs are name-based: `<lang>:<pkgpath>#<Name>` and `<lang>:<pkgpath>#<Type>.<Member>`. Do **not** use gopls `objectpath` as an ID — it is positional and rejects unexported package-level funcs/vars/consts.

Adding a language: implement `core.LanguagePlugin` in `internal/languages/<lang>/`, call `core.Register` in `init()`, add a blank import in `cmd/codemap/main.go`. Core/storage/search need no changes.

## Invariants that are easy to break

These were defects found by source audit and end-to-end tests; preserve them when editing.

1. **One `PackageIndex` per `PkgPath` in a plugin result.** `WritePackages` deletes a package's data before writing, so duplicate paths clobber each other nondeterministically. Dependency packages are indexed **in full** (symbols/refs/method sets) into the same DB; `External: true` marks them as model-level metadata but does not change persistence. When `--index-deps` is turned off, a full rebuild prunes the dependency packages via `PrunePackages`.
2. **Method sets include pointer receivers.** Use `types.NewMethodSet(types.NewPointer(named))` merged with the value-receiver set, deduplicated by name+fingerprint. Otherwise `*T` implementations are invisible to `impls` (verified against gopls).
3. **`--jobs` controls parallel extraction, not loading.** `packages.Load` runs once; `maxAutoWorkers = 4`. Parallel `go list` invocations thrash the Go build cache (measured ~3× slower).
4. **`loadMode(indexDeps bool)` adds `NeedDeps` only when dependency indexing is enabled (the default).** Without it dependency source (`Syntax`/`TypesInfo`) is unavailable and dependencies cannot be indexed. Cost: `NeedDeps` load ~41s / full index ~400s on a 615-package closure (169708 symbols). Incremental runs pass `skip_deps=true` to avoid re-extracting the unchanged dependency closure.
5. **Full rebuilds must prune ghosts.** `fullIndex` calls `storage.PrunePackages` with the current package-path set before writing; both `--full` and manifest-change-triggered rebuilds go through it.
6. **REGEXP is registered at package init, before any query.** `internal/storage/regexp.go` registers the scalar function on the driver; registering after a connection is created does not affect that connection.
7. **SCIP ranges:** 3 elements `[startLine, startChar, endChar]` for single-line, 4 elements `[startLine, startChar, endLine, endChar]` for multi-line. The third element is *not* `EndLine`. Documents set `PositionEncoding_UTF8CodeUnitOffsetFromLineStart`.
8. **Deterministic writes.** Sort collections before writing; same input must produce byte-identical results on re-index.
9. **One DB per project, anchored to root.** `codemap index <path>`, `codemap monitor [path]`, and codemap-lsp place the DB at `<root>/.codemap/index.db` when `--index-path` is not given; `-wal`/`-shm`/lock files stay inside `.codemap/`. Query commands default relative to cwd. LSP derives root from `rootUri` only when `--root` was not explicitly passed.
10. **LSP write serialization.** Auto-update (one-shot) and the monitor must never write concurrently: the monitor waits for auto-update to finish; both use `verifyConfig` + `acquireWriteLock` (config mismatch ⇒ skip and log, never clobber). Shutdown cancels the monitor first, then auto-update.

Query semantics vs gopls (verified on a real 58-package repo): `refs`/`callers` match exactly on usage sites; codemap additionally lists the definition in `refs`. Static call graph cannot see interface dynamic dispatch, function-value calls, or reflection — see `docs/LIMITATIONS.md`.

## Documentation and task tracking

- `docs/DEV_PLAN.md` — v2 development plan with source-level evidence and corrections.
- `docs/TASKS.json` — machine-readable task tracker (93 tasks, all `done`). Each task has `status`, `depends_on`, `description`, `acceptance_criteria`, `result`.
- `docs/LSP_TASKS.json` — LSP task tracker (57 tasks). Both trackers are JSON-validated in CI. When work is added, append a task, mark it `done` only after verification, fill `result` with `{date, summary, evidence}`, and validate with `python -m json.tool docs/TASKS.json` (and `docs/LSP_TASKS.json`).
- `docs/CODEMAP_LSP_PLAN.md` — LSP design/spec (§6.6.1 covers the default workspace monitor).
- `docs/MONITOR.md` — file-watch research (ReadDirectoryChangesW vs USN Journal) and monitor design.
- `docs/PERF.md` — measured baselines and the index performance optimizations.
- `docs/LIMITATIONS.md` — known static-analysis boundaries.
- `docs/THIRD_PARTY_NOTICES.md` — licenses; BSD-3-Clause attribution for gopls-derived algorithms.

Historical constraint from the request: the first release supports Go only, but the architecture must remain language-neutral; gopls index code under `internal/` cannot be imported, so its algorithms are reimplemented with attribution.
