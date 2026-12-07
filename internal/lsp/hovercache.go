package lsp

import (
	"container/list"
	"os"
	"sync"
	"time"

	"github.com/tliron/glsp/protocol_3_16"
)

// fileStamp captures the metadata used to detect whether a cached hover is
// stale. mtime+size is the same fast sentinel used by the incremental layer.
type fileStamp struct {
	modTime time.Time
	size    int64
}

func statFile(path string) (fileStamp, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileStamp{}, false
	}
	return fileStamp{modTime: info.ModTime(), size: info.Size()}, true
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
// invalidated when the defining source file changes (mtime or size differs
// from the stamp recorded at insert time).
//
// It is safe for concurrent use: LSP servers may receive overlapping requests.
type hoverCache struct {
	mu     sync.Mutex
	max    int
	ttl    time.Duration
	now    func() time.Time // injectable in tests; defaults to time.Now
	ll     *list.List
	items  map[string]*list.Element
	hits   int
	misses int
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
// is called (while holding the lock) to verify the defining file is unchanged;
// return nil/invalid from stat to treat the entry as stale.
func (c *hoverCache) Get(key string, stat func(string) (fileStamp, bool)) (*protocol.Hover, bool) {
	if c == nil || c.max <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		c.misses++
		return nil, false
	}
	e := el.Value.(*hoverCacheEntry)
	if c.ttl > 0 && c.now().Sub(e.born) >= c.ttl {
		c.remove(el)
		c.misses++
		return nil, false
	}
	if stat != nil {
		stamp, valid := stat(e.file)
		if !valid || stamp != e.stamp {
			c.remove(el)
			c.misses++
			return nil, false
		}
	}
	c.ll.MoveToFront(el)
	c.hits++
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

func (c *hoverCache) stats() (hits, misses, entries int) {
	if c == nil {
		return 0, 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses, c.ll.Len()
}
