package monitor

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jiazhoulvke/codemap/internal/config"
	_ "github.com/jiazhoulvke/codemap/internal/languages/php"
	_ "github.com/jiazhoulvke/codemap/internal/languages/python"
	_ "github.com/jiazhoulvke/codemap/internal/languages/typescript"
)

// fakeWatcher is an in-memory watcher used to drive Run deterministically.
type fakeWatcher struct {
	events chan fsnotify.Event
	errs   chan error
	added  []string
	closed bool
	mu     sync.Mutex
}

func newFakeWatcher() *fakeWatcher {
	return &fakeWatcher{events: make(chan fsnotify.Event, 64), errs: make(chan error, 8)}
}

func (f *fakeWatcher) Add(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, p)
	return nil
}
func (f *fakeWatcher) Remove(string) error           { return nil }
func (f *fakeWatcher) Events() <-chan fsnotify.Event { return f.events }
func (f *fakeWatcher) Errors() <-chan error          { return f.errs }
func (f *fakeWatcher) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}
func (f *fakeWatcher) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func withSeams(t *testing.T, fw *fakeWatcher) (*config.Config, *[]struct {
	full bool
	err  error
}) {
	t.Helper()
	origNew, origRun := newWatcher, runIndex
	t.Cleanup(func() { newWatcher, runIndex = origNew, origRun })
	newWatcher = func() (watcher, error) { return fw, nil }
	var runs []struct {
		full bool
		err  error
	}
	var mu sync.Mutex
	runIndex = func(_ context.Context, cfg *config.Config) error {
		mu.Lock()
		runs = append(runs, struct {
			full bool
			err  error
		}{full: cfg.Full})
		mu.Unlock()
		return nil
	}
	return &config.Config{Root: t.TempDir()}, &runs
}

func TestRelevant(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"main.go", true},
		{"sub/pkg/file.go", true},
		{"go.mod", true},
		{"go.sum", true},
		{"go.work", true},
		{"README.md", false},
		{"foo_test.go", true}, // .go files include tests
		{".git/config", false},
		{".codemap/index.db", false},
		{"vendor/lib/x.go", true}, // dependencies are indexed now
		{"testdata/fixture/x.go", false},
		{".worktrees/feat/main.go", false},
		{"node_modules/x.js", true},
	}
	for _, tc := range tests {
		if got := relevant(tc.path); got != tc.want {
			t.Errorf("relevant(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestMonitorDebounceCoalescesEvents(t *testing.T) {
	fw := newFakeWatcher()
	cfg, runs := withSeams(t, fw)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, Options{Debounce: 50 * time.Millisecond}) }()

	root := cfg.Root
	fw.events <- fsnotify.Event{Name: filepath.Join(root, "a.go"), Op: fsnotify.Write}
	fw.events <- fsnotify.Event{Name: filepath.Join(root, "b.go"), Op: fsnotify.Create}
	// All events within the debounce window must collapse into one run.
	time.Sleep(120 * time.Millisecond)
	if n := len(*runs); n != 1 {
		t.Fatalf("got %d reindexes, want 1 (debounce did not coalesce)", n)
	}
	if (*runs)[0].full {
		t.Fatal("initial run should be incremental")
	}
	cancel()
	<-done
	if !fw.isClosed() {
		t.Fatal("watcher not closed on shutdown")
	}
}

func TestMonitorOverflowForcesFullRebuild(t *testing.T) {
	fw := newFakeWatcher()
	cfg, runs := withSeams(t, fw)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, Options{Debounce: 50 * time.Millisecond}) }()

	fw.errs <- fsnotify.ErrEventOverflow
	time.Sleep(120 * time.Millisecond)
	if n := len(*runs); n != 1 {
		t.Fatalf("got %d reindexes, want 1", n)
	}
	if !(*runs)[0].full {
		t.Fatal("overflow should force a full rebuild")
	}
	cancel()
	<-done
}

func TestMonitorShutdownFlushesPending(t *testing.T) {
	fw := newFakeWatcher()
	cfg, runs := withSeams(t, fw)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, Options{Debounce: 5 * time.Second}) }()

	fw.events <- fsnotify.Event{Name: filepath.Join(cfg.Root, "a.go"), Op: fsnotify.Write}
	time.Sleep(20 * time.Millisecond) // event delivered, timer not fired
	cancel()
	<-done
	if n := len(*runs); n != 1 {
		t.Fatalf("shutdown should flush pending change, got %d runs", n)
	}
}

func TestMonitorNonCodeEventsIgnored(t *testing.T) {
	fw := newFakeWatcher()
	cfg, runs := withSeams(t, fw)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, Options{Debounce: 50 * time.Millisecond}) }()

	fw.events <- fsnotify.Event{Name: filepath.Join(cfg.Root, "README.md"), Op: fsnotify.Write}
	fw.events <- fsnotify.Event{Name: filepath.Join(cfg.Root, ".codemap", "index.db"), Op: fsnotify.Write}
	time.Sleep(120 * time.Millisecond)
	if n := len(*runs); n != 0 {
		t.Fatalf("non-code events triggered %d reindexes, want 0", n)
	}
	cancel()
	<-done
}

// Ensure the interface assertion stays honest.
var _ watcher = (*fakeWatcher)(nil)

func TestRelevantAcceptsPluginExtensions(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"main.go", true},
		{"go.mod", true},
		{"composer.json", true},
		{"composer.lock", true},
		{"src/Foo.php", true},
		{"src/App.vue", true},
		{"README.md", false},
		{"vendor/pkg/Foo.php", true},
	} {
		if got := relevant(tc.path); got != tc.want {
			t.Errorf("relevant(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestRelevantAcceptsPythonExtensions(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"src/app.py", true},
		{"src/app.pyi", true},
		{"pyproject.toml", true},
		{"requirements.txt", true},
		{"README.md", false},
	} {
		if got := relevant(tc.path); got != tc.want {
			t.Errorf("relevant(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}
