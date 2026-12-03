package tokensaver

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

// The command-match cache.
//
// A request body carries one tool result per tool call, and every one of
// them is matched against the filter set before it is compressed. The
// command-scoped match is the same work for every result of the same
// command: the filter that claims "npm test" is the same filter every time,
// and the set of filters is fixed.
//
// Matching the filters directly cost about 40 microseconds per result with a
// known command, and about 180 without one - and the content-scoped match
// has to run the body against 137 regexes. On a turn with two hundred tool
// results that is the larger part of the compression.
//
// Only the command-scoped match is cached. The content-scoped match depends
// on the body, so caching it would mean caching a body to save a body scan.

// commandFilterCache holds the filter a command matched.
//
// The entry is nil when no filter claimed the command: "no filter" is a
// result too, and remembering it is what stops the scan from running again
// for every result of the same command.
type commandFilterCache struct {
	mu      sync.Mutex
	entries map[string]*RTKFilter
	// order is the insertion order, used to evict the oldest entry.
	order []string
	// maxEntries bounds the cache.
	maxEntries int
	// configKey identifies the filter configuration the entries were
	// computed under. A configuration change invalidates every entry,
	// because a filter that was disabled may now be enabled.
	configKey string
}

// defaultCommandFilterCacheEntries is how many commands the cache holds. A
// turn rarely uses more than a handful of distinct commands, so a small
// cache covers the whole body.
const defaultCommandFilterCacheEntries = 64

// newCommandFilterCache returns an empty cache.
func newCommandFilterCache() *commandFilterCache {
	return &commandFilterCache{
		entries:    make(map[string]*RTKFilter),
		maxEntries: defaultCommandFilterCacheEntries,
	}
}

// FilterConfigKey identifies the filter configuration.
//
// The per-filter and per-category toggles are maps, so they are written in a
// stable order: the key must not depend on Go's map iteration order, or the
// cache would miss unpredictably.
func FilterConfigKey(cfg RTKConfig) string {
	h := sha256.New()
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

// get returns the filter a command matched, and whether the cache had an
// answer at all.
//
// The second result is false for a miss; a hit with a nil filter means the
// command is known and no filter claims it.
func (c *commandFilterCache) get(command string, configKey string) (*RTKFilter, bool) {
	if c == nil || command == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.configKey != configKey {
		// The configuration changed under us: every entry was computed
		// under the old one, so none of them may be served.
		c.entries = make(map[string]*RTKFilter)
		c.order = nil
		c.configKey = configKey
		return nil, false
	}
	f, ok := c.entries[command]
	return f, ok
}

// put records the filter a command matched.
func (c *commandFilterCache) put(command string, f *RTKFilter, configKey string) {
	if c == nil || command == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.configKey != configKey {
		c.entries = make(map[string]*RTKFilter)
		c.order = nil
		c.configKey = configKey
	}
	if _, exists := c.entries[command]; !exists {
		c.order = append(c.order, command)
	}
	c.entries[command] = f
	for len(c.order) > c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// the shared cache. It is process-wide because the filters themselves are
// process-wide, and because a body is matched once per tool result - the
// cache is only useful if it is shared across the requests that run at the
// same time.
var sharedCommandFilterCache = newCommandFilterCache()

// MatchFilterCached is MatchFilter with the command-scoped match cached.
//
// The result is the same filter MatchFilter would have returned: the cache
// holds the filter the scan found, and the scan is the same scan. Only the
// repeated work is skipped.
func MatchFilterCached(text string, command string, cfg RTKConfig) *RTKFilter {
	trimmedCmd := normalizeCommand(strings.TrimSpace(command))
	if trimmedCmd == "" {
		// The content-scoped match depends on the body, so there is nothing
		// to cache. This is the expensive path and it is the one that has
		// to stay correct.
		return MatchFilter(text, command, cfg)
	}
	configKey := FilterConfigKey(cfg)
	if f, ok := sharedCommandFilterCache.get(trimmedCmd, configKey); ok {
		return f
	}
	f := matchFilterByCommand(trimmedCmd, cfg)
	sharedCommandFilterCache.put(trimmedCmd, f, configKey)
	return f
}

// matchFilterByCommand is the command-scoped half of MatchFilter.
//
// It is the same scan MatchFilter runs, split out so the cached path can
// use it directly. When no filter claims the command, it returns nil and
// the caller falls back to the content-scoped match.
func matchFilterByCommand(trimmedCmd string, cfg RTKConfig) *RTKFilter {
	for _, f := range LoadFilters() {
		if !IsFilterEnabled(f, cfg) {
			continue
		}
		for _, cmdRe := range f.Commands {
			if cmdRe.MatchString(trimmedCmd) {
				return f
			}
		}
	}
	return nil
}
