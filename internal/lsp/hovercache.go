package lsp

import (
	"container/list"
	"crypto/sha256"
	"os"
	"sync"
	"time"

	"github.com/tliron/glsp/protocol_3_16"
)

// fileStamp captures the state of the defining source file at the time a
// hover was computed. A content hash is included so that edits which preserve
// both size and mtime (possible on coarse-granality filesystems) are still
// detected as changes.
type fileStamp struct {
	modTime time.Time
	size    int64
	hash    [sha256.Size]byte
}

// statFile reads and hashes the file in one pass. It is deliberately more
// thorough than the incremental layer's mtime+size sentinel: hover correctness
// requires detecting any content change, and hover is low-frequency.
func statFile(path string) (fileStamp, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileStamp{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileStamp{}, false
	}
	return fileStamp{
		modTime: info.ModTime(),
		size:    info.Size(),
		hash:    sha256.Sum256(data),
	}, true
}

// hoverCacheEntry is one LRU entry.
type hoverCacheEntry struct {
	key   string
	value *protocol.Hover
	file  string // defining file (relative to root); used for stale detection
	stamp fileStamp
	born  time.Time
}

// hoverCache is a bounded, TTL-aware LRU cache for hover results. Entries are
// invalidated when the defining source file changes or the entry expires.
//
// It is safe for concurrent use: LSP servers may receive overlapping requests.
type hoverCache struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	now   func() time.Time // injectable in tests; defaults to time.Now
	ll    *list.List
	items map[string]*list.Element
}

// newHoverCache returns an empty cache. max<=0 disables caching; ttl<=0 means
// no time-based expiry.
func newHoverCache(max int, ttl time.Duration) *hoverCache {
	return &hoverCache{
		max:   max,
		ttl:   ttl,
		now:   time.Now,
		ll:    list.New(),
		items: make(map[string]*list.Element),
	}
}

// Get returns the cached hover for key if it is still valid. The stat function
// is called OUTSIDE the lock (it performs file I/O) and must return the current
// stamp of the path it receives; returning invalid makes the entry stale.
func (c *hoverCache) Get(key string, stat func(string) (fileStamp, bool)) (*protocol.Hover, bool) {
	if c == nil || c.max <= 0 {
		return nil, false
	}

	c.mu.Lock()
	el, ok := c.items[key]
	if !ok {
		c.mu.Unlock()
		return nil, false
	}
	e := el.Value.(*hoverCacheEntry)
	if c.ttl > 0 && c.now().Sub(e.born) >= c.ttl {
		c.remove(el)
		c.mu.Unlock()
		return nil, false
	}
	c.mu.Unlock()

	// File I/O happens without holding the lock so concurrent hits are not
	// serialized behind syscalls.
	if stat != nil {
		stamp, valid := stat(e.file)
		if !valid || stamp != e.stamp {
			c.mu.Lock()
			// Only remove if the entry was not replaced/removed meanwhile.
			if current, exists := c.items[key]; exists && current == el {
				c.remove(el)
			}
			c.mu.Unlock()
			return nil, false
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// Re-check: another goroutine may have expired/replaced this entry while
	// we were doing I/O.
	if current, exists := c.items[key]; !exists || current != el {
		return nil, false
	}
	c.ll.MoveToFront(el)
	return e.value, true
}

// Put inserts or replaces key. stamp is the defining file's metadata at the
// time the hover was computed.
func (c *hoverCache) Put(key string, value *protocol.Hover, file string, stamp fileStamp) {
	if c == nil || c.max <= 0 || value == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[key]; ok {
		e := el.Value.(*hoverCacheEntry)
		e.value = value
		e.file = file
		e.stamp = stamp
		e.born = c.now()
		c.ll.MoveToFront(el)
		return
	}
	e := &hoverCacheEntry{key: key, value: value, file: file, stamp: stamp, born: c.now()}
	c.items[key] = c.ll.PushFront(e)
	for c.ll.Len() > c.max {
		c.remove(c.ll.Back())
	}
}

func (c *hoverCache) remove(el *list.Element) {
	e := el.Value.(*hoverCacheEntry)
	delete(c.items, e.key)
	c.ll.Remove(el)
}

// Clear drops all entries (used when the index is rebuilt so stale hovers
// based on old symbol data cannot survive).
func (c *hoverCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[string]*list.Element)
}
