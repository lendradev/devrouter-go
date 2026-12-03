package tokensaver

import (
	"testing"
	"time"
)

// The compression cache is what stops a failover chain from paying the
// compression cost once per provider. These cases pin the behaviour a hit
// depends on: the same body under the same settings gives the same bytes,
// and a different body or a different setting does not.

// A hit returns the stored bytes and the stored accounting.
func TestCompressionCache_HitReturnsStoredResult(t *testing.T) {
	cache := NewCompressionCache(4, time.Minute)
	key := CompressionCacheKey([]byte("body"), DefaultRTKConfig())
	cache.Put(key, &CompressionCacheEntry{
		Compressed:  []byte("compressed"),
		OrigTokens:  100,
		SavedTokens: 40,
		SavedPct:    40,
	})
	entry, ok := cache.Get(key)
	if !ok {
		t.Fatal("the entry was stored but not found")
	}
	if string(entry.Compressed) != "compressed" {
		t.Errorf("Compressed = %q, want %q", entry.Compressed, "compressed")
	}
	if entry.OrigTokens != 100 || entry.SavedTokens != 40 || entry.SavedPct != 40 {
		t.Errorf("accounting = %+v, want the stored values", entry)
	}
}

// A miss on an unknown key.
func TestCompressionCache_MissOnUnknownKey(t *testing.T) {
	cache := NewCompressionCache(4, time.Minute)
	if _, ok := cache.Get(CompressionCacheKey([]byte("other"), DefaultRTKConfig())); ok {
		t.Fatal("a key that was never stored must not be found")
	}
}

// The key must not depend on Go's map iteration order, or the same body
// would miss half the time.
func TestCompressionCacheKey_IsStableAcrossCalls(t *testing.T) {
	cfg := DefaultRTKConfig()
	first := CompressionCacheKey([]byte("body"), cfg)
	for i := 0; i < 50; i++ {
		if got := CompressionCacheKey([]byte("body"), cfg); got != first {
			t.Fatalf("key changed between calls: %s != %s", got, first)
		}
	}
}

// A different body is a different key.
func TestCompressionCacheKey_DiffersByBody(t *testing.T) {
	cfg := DefaultRTKConfig()
	if CompressionCacheKey([]byte("a"), cfg) == CompressionCacheKey([]byte("b"), cfg) {
		t.Fatal("two different bodies must not share a key")
	}
}

// A different setting is a different key: the same body compressed under
// two configurations is not the same bytes.
func TestCompressionCacheKey_DiffersByConfig(t *testing.T) {
	a := DefaultRTKConfig()
	b := DefaultRTKConfig()
	b.MaxLines = a.MaxLines + 1
	if CompressionCacheKey([]byte("body"), a) == CompressionCacheKey([]byte("body"), b) {
		t.Fatal("two different configurations must not share a key")
	}
}

// The category and filter toggles are maps, so the key must not depend on
// their iteration order either.
func TestCompressionCacheKey_DiffersByCategoryToggle(t *testing.T) {
	a := DefaultRTKConfig()
	b := DefaultRTKConfig()
	b.Categories = map[string]bool{"git": true, "build": true, "test": true, "package": true, "docker": true, "system": false}
	if CompressionCacheKey([]byte("body"), a) == CompressionCacheKey([]byte("body"), b) {
		t.Fatal("a changed category toggle must change the key")
	}
}

// The cache is bounded in entries: it drops the oldest first.
func TestCompressionCache_EvictsOldestBeyondBound(t *testing.T) {
	cache := NewCompressionCache(2, time.Minute)
	for _, body := range []string{"a", "b", "c"} {
		key := CompressionCacheKey([]byte(body), DefaultRTKConfig())
		cache.Put(key, &CompressionCacheEntry{Compressed: []byte(body)})
	}
	if cache.Len() != 2 {
		t.Errorf("Len = %d, want 2", cache.Len())
	}
	if _, ok := cache.Get(CompressionCacheKey([]byte("a"), DefaultRTKConfig())); ok {
		t.Error("the oldest entry must have been evicted")
	}
}

// An entry older than the TTL is not served.
func TestCompressionCache_ExpiredEntryIsNotServed(t *testing.T) {
	cache := NewCompressionCache(4, time.Minute)
	now := time.Now()
	cache.now = func() time.Time { return now }
	key := CompressionCacheKey([]byte("body"), DefaultRTKConfig())
	cache.Put(key, &CompressionCacheEntry{Compressed: []byte("compressed")})

	later := now.Add(2 * time.Minute)
	cache.now = func() time.Time { return later }
	if _, ok := cache.Get(key); ok {
		t.Fatal("an expired entry must not be served")
	}
}

// A nil cache is a safe no-op, so a handler without one still works.
func TestCompressionCache_NilCacheIsSafe(t *testing.T) {
	var cache *CompressionCache
	if _, ok := cache.Get("key"); ok {
		t.Error("a nil cache must not report a hit")
	}
	cache.Put("key", &CompressionCacheEntry{})
	if cache.Len() != 0 {
		t.Error("a nil cache must report no entries")
	}
}
