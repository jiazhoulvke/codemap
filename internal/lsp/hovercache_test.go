package lsp

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/tliron/glsp/protocol_3_16"
)

func testHover(value string) *protocol.Hover {
	return &protocol.Hover{Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: value}}
}

func hoverValue(h *protocol.Hover) string {
	if h == nil {
		return ""
	}
	if mc, ok := h.Contents.(protocol.MarkupContent); ok {
		return mc.Value
	}
	return ""
}

func cacheSize(c *hoverCache) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

func TestHoverCacheLRUEviction(t *testing.T) {
	c := newHoverCache(2, 0)
	stamp := fileStamp{size: 1}
	stat := func(string) (fileStamp, bool) { return stamp, true }

	c.Put("a", testHover("a"), "a.go", stamp)
	c.Put("b", testHover("b"), "b.go", stamp)
	if v, ok := c.Get("a", stat); !ok || hoverValue(v) != "a" {
		t.Fatalf("expected a hit, got %q %t", hoverValue(v), ok)
	}
	c.Put("c", testHover("c"), "c.go", stamp) // should evict b (least recently used)
	if _, ok := c.Get("b", stat); ok {
		t.Fatal("b should have been evicted")
	}
	if v, ok := c.Get("a", stat); !ok || hoverValue(v) != "a" {
		t.Fatalf("a should survive: %q %t", hoverValue(v), ok)
	}
	if v, ok := c.Get("c", stat); !ok || hoverValue(v) != "c" {
		t.Fatalf("c should be present: %q %t", hoverValue(v), ok)
	}
	if n := cacheSize(c); n != 2 {
		t.Fatalf("entries = %d, want 2", n)
	}
}

func TestHoverCacheTTL(t *testing.T) {
	c := newHoverCache(10, time.Minute)
	now := time.Now()
	c.now = func() time.Time { return now }
	stamp := fileStamp{size: 1}
	stat := func(string) (fileStamp, bool) { return stamp, true }

	c.Put("a", testHover("a"), "a.go", stamp)
	now = now.Add(30 * time.Second)
	if v, ok := c.Get("a", stat); !ok || hoverValue(v) != "a" {
		t.Fatalf("should hit before TTL: %q %t", hoverValue(v), ok)
	}
	now = now.Add(31 * time.Second) // 61s total
	if _, ok := c.Get("a", stat); ok {
		t.Fatal("should expire after TTL")
	}
	if n := cacheSize(c); n != 0 {
		t.Fatalf("expired entry not removed: %d", n)
	}
}

func TestHoverCacheFileChangeInvalidates(t *testing.T) {
	c := newHoverCache(10, 0)
	stamp := fileStamp{size: 100, modTime: time.Now()}
	c.Put("a", testHover("a"), "a.go", stamp)
	if v, ok := c.Get("a", func(string) (fileStamp, bool) { return stamp, true }); !ok || hoverValue(v) != "a" {
		t.Fatalf("initial hit failed: %q %t", hoverValue(v), ok)
	}
	// Same path, changed mtime -> stale.
	changed := fileStamp{size: 100, modTime: stamp.modTime.Add(time.Second)}
	if _, ok := c.Get("a", func(string) (fileStamp, bool) { return changed, true }); ok {
		t.Fatal("cache entry should be invalidated when file mtime changes")
	}
	// Same path, changed size -> stale.
	c.Put("b", testHover("b"), "b.go", stamp)
	changedSize := fileStamp{size: 101, modTime: stamp.modTime}
	if _, ok := c.Get("b", func(string) (fileStamp, bool) { return changedSize, true }); ok {
		t.Fatal("cache entry should be invalidated when file size changes")
	}
	// Missing file -> stale.
	c.Put("c", testHover("c"), "c.go", stamp)
	if _, ok := c.Get("c", func(string) (fileStamp, bool) { return fileStamp{}, false }); ok {
		t.Fatal("cache entry should be invalidated when file cannot be stat'ed")
	}
}

// TestHoverCacheStatReceivesDefiningFile guards against a wiring bug where Get
// would pass the cache key (or an empty path) to stat instead of the stored
// defining file: every callback in the other tests ignores its argument.
func TestHoverCacheStatReceivesDefiningFile(t *testing.T) {
	c := newHoverCache(10, 0)
	stamp := fileStamp{size: 1}
	c.Put("sym-key", testHover("v"), "pkg/defining_file.go", stamp)
	var got string
	if _, ok := c.Get("sym-key", func(path string) (fileStamp, bool) {
		got = path
		return stamp, true
	}); !ok {
		t.Fatal("expected cache hit")
	}
	if got != "pkg/defining_file.go" {
		t.Fatalf("stat received %q, want the defining file path", got)
	}
}

// TestHoverCacheContentHashInvalidates covers the case mtime+size cannot see:
// same size, same mtime, different content.
func TestHoverCacheContentHashInvalidates(t *testing.T) {
	c := newHoverCache(10, 0)
	stamp := fileStamp{size: 100, modTime: time.Now(), hash: [32]byte{1: 1}}
	c.Put("a", testHover("a"), "a.go", stamp)
	changedHash := stamp
	changedHash.hash[0] = 99
	if _, ok := c.Get("a", func(string) (fileStamp, bool) { return changedHash, true }); ok {
		t.Fatal("cache entry should be invalidated when content hash changes")
	}
	if n := cacheSize(c); n != 0 {
		t.Fatalf("stale entry not removed: %d", n)
	}
}

func TestHoverCacheDisabled(t *testing.T) {
	c := newHoverCache(0, 0)
	stamp := fileStamp{size: 1}
	c.Put("a", testHover("a"), "a.go", stamp)
	if _, ok := c.Get("a", func(string) (fileStamp, bool) { return stamp, true }); ok {
		t.Fatal("max=0 should disable caching")
	}
}

func TestHoverCacheClear(t *testing.T) {
	c := newHoverCache(10, 0)
	stamp := fileStamp{size: 1}
	stat := func(string) (fileStamp, bool) { return stamp, true }
	c.Put("a", testHover("a"), "a.go", stamp)
	c.Put("b", testHover("b"), "b.go", stamp)
	c.Clear()
	if _, ok := c.Get("a", stat); ok {
		t.Fatal("Clear should drop all entries")
	}
	if _, ok := c.Get("b", stat); ok {
		t.Fatal("Clear should drop all entries")
	}
}

func TestHoverCacheConcurrent(t *testing.T) {
	c := newHoverCache(128, time.Minute)
	stamp := fileStamp{size: 1}
	stat := func(string) (fileStamp, bool) { return stamp, true }
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("k%d", i%8)
			c.Put(key, testHover(key), "f.go", stamp)
			c.Get(key, stat)
		}(i)
	}
	wg.Wait()
	if n := cacheSize(c); n > 8 {
		t.Fatalf("entries = %d, want <= 8", n)
	}
}
