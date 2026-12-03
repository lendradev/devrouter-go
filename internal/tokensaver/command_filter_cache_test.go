package tokensaver

import (
	"testing"
)

// The command-scoped match is cached, because a turn with two hundred tool
// results paid the scan two hundred times. The cache must not change which
// filter is chosen: a cached answer that differs from the scan would
// rewrite a body the agent asked for.

// matchFilterUncached is MatchFilter with the cache bypassed. It is the
// reference the cached path is checked against.
func matchFilterUncached(text string, command string, cfg RTKConfig) *RTKFilter {
	trimmedCmd := normalizeCommand(command)
	filters := LoadFilters()
	if trimmedCmd != "" {
		for _, f := range filters {
			if !IsFilterEnabled(f, cfg) {
				continue
			}
			for _, cmdRe := range f.Commands {
				if cmdRe.MatchString(trimmedCmd) {
					return f
				}
			}
		}
	}
	for _, f := range filters {
		if !IsFilterEnabled(f, cfg) {
			continue
		}
		if f.ID == "generic-output" {
			continue
		}
		if trimmedCmd != "" && len(f.Commands) > 0 {
			continue
		}
		for _, patRe := range f.Patterns {
			if patRe.MatchString(text) {
				return f
			}
		}
	}
	for _, f := range filters {
		if f.ID == "generic-output" && IsFilterEnabled(f, cfg) {
			return f
		}
	}
	return nil
}

// A command a filter claims must be matched to that same filter whether the
// answer came from the cache or from the scan.
func TestMatchFilter_CachedAnswerMatchesTheScan(t *testing.T) {
	cfg := DefaultRTKConfig()
	cases := []struct {
		text    string
		command string
	}{
		{"PASS suite one\nok", "npm test"},
		{"diff --git a/x b/x\n+line", "git diff"},
		{"total 12\ndrwxr-xr-x", "ls -la"},
		{"some prose that matches nothing", "echo hello"},
		{"PASS suite one\nok", "cargo test"},
		{"docker ps output", "docker ps"},
	}
	for _, tc := range cases {
		want := matchFilterUncached(tc.text, tc.command, cfg)
		// Prime the cache, then read it back: the second answer must be the
		// same filter as the scan.
		first := MatchFilter(tc.text, tc.command, cfg)
		second := MatchFilter(tc.text, tc.command, cfg)
		if filterID(first) != filterID(want) {
			t.Errorf("command %q: first answer = %q, scan = %q", tc.command, filterID(first), filterID(want))
		}
		if filterID(second) != filterID(want) {
			t.Errorf("command %q: cached answer = %q, scan = %q", tc.command, filterID(second), filterID(want))
		}
	}
}

// A command no filter claims must stay unclaimed after the cache is warm.
func TestMatchFilter_CachedAnswerKeepsAnUnclaimedCommandUnclaimed(t *testing.T) {
	cfg := DefaultRTKConfig()
	text := "PASS suite one\nok"
	command := "some-command-no-filter-claims"

	want := matchFilterUncached(text, command, cfg)
	MatchFilter(text, command, cfg)
	got := MatchFilter(text, command, cfg)
	if filterID(got) != filterID(want) {
		t.Errorf("cached answer = %q, scan = %q", filterID(got), filterID(want))
	}
}

// The compression result must be the same whether the filter came from the
// cache or from the scan. This is the case that matters: a different filter
// rewrites the body differently.
func TestCompressText_SameResultWhetherTheFilterWasCached(t *testing.T) {
	cfg := DefaultRTKConfig()
	text := "PASS suite one\nPASS suite two\nFAIL suite three\n"

	// The first call warms the cache, the second is served from it.
	warm := CompressTextDetailedWithCommand(text, "npm test", cfg)
	cached := CompressTextDetailedWithCommand(text, "npm test", cfg)
	if warm.Text != cached.Text {
		t.Errorf("the cached result differs:\nwarm:   %q\ncached: %q", warm.Text, cached.Text)
	}
}

// Changing the filter configuration must invalidate the cache: a filter
// that was disabled may now be enabled.
func TestCommandFilterCache_ConfigurationChangeInvalidatesTheEntries(t *testing.T) {
	cache := newCommandFilterCache()
	enabled := DefaultRTKConfig()
	disabled := DefaultRTKConfig()
	disabled.Filters = map[string]bool{"test-jest": false}

	key := FilterConfigKey(enabled)
	f := &RTKFilter{ID: "test-jest"}
	cache.put("npm test", f, key)

	if got, ok := cache.get("npm test", FilterConfigKey(enabled)); !ok || got == nil {
		t.Fatal("the entry was stored but not found")
	}
	if _, ok := cache.get("npm test", FilterConfigKey(disabled)); ok {
		t.Error("a configuration change must invalidate the entries")
	}
}

// The cache is bounded: it drops the oldest command first.
func TestCommandFilterCache_EvictsOldestBeyondBound(t *testing.T) {
	cache := newCommandFilterCache()
	cache.maxEntries = 2
	key := FilterConfigKey(DefaultRTKConfig())
	for _, cmd := range []string{"a", "b", "c"} {
		cache.put(cmd, &RTKFilter{ID: cmd}, key)
	}
	if _, ok := cache.get("a", key); ok {
		t.Error("the oldest entry must have been evicted")
	}
	if _, ok := cache.get("c", key); !ok {
		t.Error("the newest entry must still be there")
	}
}

// filterID names a filter for an assertion, and answers for a nil filter.
func filterID(f *RTKFilter) string {
	if f == nil {
		return "<none>"
	}
	return f.ID
}
