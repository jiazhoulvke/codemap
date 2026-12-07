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
	_, _, n := c.stats()
	if n != 2 {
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
	_, _, n := c.stats()
	if n != 0 {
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
	_, _, n := c.stats()
	if n > 8 {
		t.Fatalf("entries = %d, want <= 8", n)
	}
}
