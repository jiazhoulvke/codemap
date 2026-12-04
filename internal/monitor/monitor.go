// Package monitor watches a code repository and keeps its semantic index
// up to date by triggering incremental reindexes after file changes.
package monitor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/core"
)

// DefaultDebounce is the quiet period after the last file event before a
// reindex is triggered. Three seconds keeps a burst of saves (IDEs often
// write a file several times) down to a single index run.
const DefaultDebounce = 3 * time.Second

// Options controls the monitor loop.
type Options struct {
	Debounce time.Duration
	// OnUpdate is called after each reindex with whether it was a full
	// rebuild and any error. Nil is allowed.
	OnUpdate func(full bool, err error)
	// RunIndex overrides the reindex function. Callers that need to guard
	// writes (e.g. the LSP's config verification and advisory lock) can
	// inject a wrapper. Nil uses analyze.RunIndex.
	RunIndex func(context.Context, *config.Config) error
}

// watcher is the subset of fsnotify.Watcher used by Run, factored out so
// tests can drive the loop deterministically.
type watcher interface {
	Add(string) error
	Remove(string) error
	Events() <-chan fsnotify.Event
	Errors() <-chan error
	Close() error
}

type fsnotifyWatcher struct{ *fsnotify.Watcher }

func (w fsnotifyWatcher) Events() <-chan fsnotify.Event { return w.Watcher.Events }
func (w fsnotifyWatcher) Errors() <-chan error          { return w.Watcher.Errors }

// newWatcher is a seam for tests.
var newWatcher = func() (watcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return fsnotifyWatcher{w}, nil
}

// runIndex is a seam for tests; production code uses analyze.RunIndex.
var runIndex = analyze.RunIndex

// relevant reports whether a changed path can affect the index. Directories
// are relevant so newly created subdirectories can be registered with the
// watcher on platforms without native recursive watching (Linux/macOS).
func relevant(path string) bool {
	base := filepath.Base(path)
	switch base {
	case "go.mod", "go.sum", "go.work", "go.work.sum", "composer.json", "composer.lock", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt":
		return true
	}
	// Accept any extension claimed by a registered language plugin (and .go
	// even in test binaries without plugins). A hardcoded .go check would
	// silently ignore PHP/TypeScript edits, making auto-update useless.
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".go" {
		known := false
		for _, p := range core.All() {
			for _, e := range p.Extensions() {
				if ext == strings.ToLower(e) {
					known = true
					break
				}
			}
			if known {
				break
			}
		}
		if !known {
			return false
		}
	}
	// Ignore generated/ vendored trees. Check every path component so a
	// change under any excluded directory is skipped.
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case ".git", ".codemap", ".worktrees", "testdata":
			return false
		}
	}
	return true
}

// isDirEvent reports whether the event is for a directory (as opposed to a
// file). We use the path's extension as a cheap signal: directories rarely
// end in ".go" or match a manifest name. A newly created directory has no
// extension, so we register it on Create events.
func maybeDirectory(path string) bool {
	if relevant(path) {
		return false
	}
	ext := filepath.Ext(path)
	return ext == "" || ext == "."+filepath.Base(path)
}

// addTree registers root and every existing subdirectory with the watcher.
// On Windows fsnotify uses a single recursive handle (bWatchSubtree=true),
// so the extra Add calls are cheap no-ops; on Linux/macOS they are required.
func addTree(w watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // tolerate unreadable dirs
		}
		if !d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr == nil && rel != "." {
			for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
				switch part {
				case ".git", ".codemap", ".worktrees":
					return filepath.SkipDir
				}
			}
		}
		return w.Add(path)
	})
}

// Run watches cfg.Root until ctx is cancelled. File events are debounced
// for opts.Debounce and then applied via analyze.RunIndex. Buffer overflows
// set a full-rebuild flag so the next run reconstructs the index from
// scratch (the incremental detector cannot recover lost events).
func Run(ctx context.Context, cfg *config.Config, opts Options) error {
	if opts.Debounce <= 0 {
		opts.Debounce = DefaultDebounce
	}
	w, err := newWatcher()
	if err != nil {
		return fmt.Errorf("monitor: create watcher: %w", err)
	}
	defer w.Close()

	if err := addTree(w, cfg.Root); err != nil {
		return fmt.Errorf("monitor: watch tree: %w", err)
	}

	notify := func(full bool, runErr error) {
		if opts.OnUpdate != nil {
			opts.OnUpdate(full, runErr)
		}
	}

	var timer *time.Timer
	var timerC <-chan time.Time
	fullRebuild := false
	pending := false
	schedule := func() {
		pending = true
		if timer == nil {
			timer = time.NewTimer(opts.Debounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(opts.Debounce)
		}
		timerC = timer.C
	}

	reindexFn := opts.RunIndex
	if reindexFn == nil {
		reindexFn = runIndex
	}
	reindex := func() {
		runCfg := *cfg // copy so the caller's config is never mutated
		runCfg.Full = fullRebuild || cfg.Full
		err := reindexFn(ctx, &runCfg)
		completedFull := runCfg.Full
		fullRebuild = false
		pending = false
		notify(completedFull, err)
	}

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			if pending {
				// Flush pending changes once before exiting.
				reindex()
			}
			return nil

		case ev, ok := <-w.Events():
			if !ok {
				return nil
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			if relevant(ev.Name) {
				schedule()
				continue
			}
			// New directory: register it so its files can be watched on
			// platforms without native recursive watching.
			if ev.Op&fsnotify.Create != 0 && maybeDirectory(ev.Name) {
				if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
					_ = w.Add(ev.Name)
					continue
				}
			}

		case err, ok := <-w.Errors():
			if !ok {
				return nil
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) ||
				strings.Contains(strings.ToLower(err.Error()), "more_data") ||
				strings.Contains(strings.ToLower(err.Error()), "notify_enum_dir") {
				// Events were lost: schedule a full rebuild.
				fullRebuild = true
				schedule()
				continue
			}
			notify(false, fmt.Errorf("monitor: watcher error: %w", err))

		case <-timerC:
			timerC = nil
			reindex()
		}
	}
}
