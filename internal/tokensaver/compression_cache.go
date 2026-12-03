package tokensaver

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"sync"
	"time"
)

// The compression cache.
//
// A request that fails over walks the same body through several providers:
// the first provider is dead, the second times out, the third answers. Each
// attempt compressed the body from scratch, so the cost of the compression
// was paid once per provider rather than once per request.
//
// On a long agent turn that cost is not small. The tool output of a few
// hundred kilobytes took the better part of a second to compress, and a
// failover chain of three dead providers paid it three times before a single
// token reached the upstream.
//
// The cache keys on the body and the settings that shape the result, so a
// hit returns exactly the bytes the miss would have produced. It is bounded
// in both entries and age, because the bodies are large and a stale entry
// only wastes memory.
//
// The cache is deliberately per-process and in-memory. It holds request
// bodies, which are the operator's traffic: keeping them on disk would turn
// a speed-up into a privacy problem.

// CompressionCacheEntry is one cached compression result.
type CompressionCacheEntry struct {
	// Compressed is the body the savers produced.
	Compressed []byte
	// OrigTokens, SavedTokens and SavedPct are the accounting the caller
	// reports. They are cached with the bytes so a hit reports the same
	// numbers as the miss it replaces.
	OrigTokens  int
	SavedTokens int
	SavedPct    int
	// StoredAt is when the entry was written, used for the age bound.
	StoredAt time.Time
}

// CompressionCache bounds the memory a run of large request bodies can hold.
type CompressionCache struct {
	mu      sync.Mutex
	entries map[string]*CompressionCacheEntry
	order   []string
	// maxEntries bounds the entry count. The oldest entry is evicted first.
	maxEntries int
	// ttl bounds the age of an entry. A body that old is not worth the
	// memory, and a request body is not likely to be retried for minutes.
	ttl time.Duration
	// now is the clock, replaced in tests.
	now func() time.Time
}

// DefaultCompressionCacheEntries is how many compressed bodies the cache
// holds. Each entry is a request body, so the count is what bounds the
// memory rather than a byte budget: the sizes vary too much for a byte
// budget to be predictable.
const DefaultCompressionCacheEntries = 32

// DefaultCompressionCacheTTL is how long a cached compression stays usable.
// It is short on purpose: the win is the failover chain of one request, and
// a body that is not retried within a minute was not retried at all.
const DefaultCompressionCacheTTL = 2 * time.Minute

// NewCompressionCache returns a cache with the given bounds. A maxEntries of
// zero or less uses the default; a ttl of zero or less uses the default.
func NewCompressionCache(maxEntries int, ttl time.Duration) *CompressionCache {
	if maxEntries <= 0 {
		maxEntries = DefaultCompressionCacheEntries
	}
	if ttl <= 0 {
		ttl = DefaultCompressionCacheTTL
	}
	return &CompressionCache{
		entries:    make(map[string]*CompressionCacheEntry),
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        time.Now,
	}
}

// CompressionCacheKey builds the key for one compression.
//
// The settings that shape the result are part of the key, because a body
// compressed under one RTK configuration is not the same bytes as the same
// body compressed under another.
//
// The key deliberately does NOT name the provider or the model. The stage
// this cache guards - the tool-output compression - is the same work for
// every provider, and the point of the cache is the failover chain: a body
// that went to a dead provider must not be compressed again for the next
// one. A key that named the provider would miss on every hop and buy
// nothing.
//
// The body is hashed rather than stored: the key is a map key, and a request
// body can be large.
func CompressionCacheKey(body []byte, cfg RTKConfig) string {
	h := sha256.New()
	h.Write(body)
	h.Write([]byte{0})
	// The configuration that changes the output. The category and filter
	// toggles are maps, so they are written in a stable order.
	h.Write([]byte(cfg.Mode))
	h.Write([]byte{0})
	h.Write([]byte(cfg.Intensity))
	h.Write([]byte{0})
	h.Write([]byte(cfg.RawRetention))
	h.Write([]byte{0})
	h.Write([]byte(strconv.Itoa(cfg.MaxLines)))
	h.Write([]byte{0})
	h.Write([]byte(strconv.Itoa(cfg.MaxChars)))
	h.Write([]byte{0})
	if cfg.Deduplicate {
		h.Write([]byte{1})
	}
	h.Write([]byte{0})
	for _, key := range sortedKeys(cfg.Categories) {
		h.Write([]byte(key))
		h.Write([]byte{0})
		if cfg.Categories[key] {
			h.Write([]byte{1})
		}
		h.Write([]byte{0})
	}
	for _, key := range sortedKeys(cfg.Filters) {
		h.Write([]byte(key))
		h.Write([]byte{0})
		if cfg.Filters[key] {
			h.Write([]byte{1})
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Get returns a cached compression, if one is held and still fresh.
func (c *CompressionCache) Get(key string) (*CompressionCacheEntry, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if c.now().Sub(entry.StoredAt) > c.ttl {
		c.deleteLocked(key)
		return nil, false
	}
	return entry, true
}

// Put stores a compression.
func (c *CompressionCache) Put(key string, entry *CompressionCacheEntry) {
	if c == nil || key == "" || entry == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	entry.StoredAt = c.now()
	c.entries[key] = entry
	// Evict the oldest entries until the cache is back within its bound.
	for len(c.order) > c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// deleteLocked drops one entry. The caller holds the lock.
func (c *CompressionCache) deleteLocked(key string) {
	delete(c.entries, key)
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// Len returns how many entries the cache holds.
func (c *CompressionCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// sortedKeys returns the map's keys in a stable order, so the cache key
// does not depend on Go's map iteration order.
func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
