package chat

import (
	"encoding/json/v2"
	"fmt"
	"testing"

	"9router/proxy/internal/handlers/shared"
	"9router/proxy/internal/tokensaver"
)

// The tool-output compression is the expensive stage of the token savers, and
// a failover chain hands the same body to every member in turn. Without a
// cache the compression cost was paid once per provider, so a chain of dead
// providers spent the time recompressing a body nobody had received.
//
// These cases pin that the cache returns the same bytes the miss produced,
// and that it does not change what the savers do.

// A body with a tool result the RTK filter will rewrite: repeated lines
// that the deduplication stage folds.
//
// The result has to be over the compression threshold - a smaller one is
// left alone by design - so the body carries enough lines to be worth
// compressing.
func compressionTestBody() []byte {
	var content string
	for i := 0; i < 60; i++ {
		content += fmt.Sprintf("PASS suite one\n")
	}
	msgs := []map[string]any{
		{"role": "user", "content": "run the tests"},
		{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01", "name": "Bash", "input": map[string]any{"command": "npm test"}},
		}},
		{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01", "content": content},
		}},
	}
	body, _ := json.Marshal(map[string]any{"messages": msgs})
	return body
}

// The second call returns the same bytes as the first: that is the whole
// point of the cache, and a difference would mean the failover chain sent
// two different bodies to two providers.
func TestCompressToolOutputs_SecondCallReturnsTheSameBytes(t *testing.T) {
	h := &ChatHandler{
		TokenSaver:       newRTKTestConfig(),
		CompressionCache: tokensaver.NewCompressionCache(8, 0),
	}

	body := compressionTestBody()
	first, firstOrig, firstSaved, firstPct := h.compressToolOutputs(body, tokensaver.DefaultRTKConfig())
	second, secondOrig, secondSaved, secondPct := h.compressToolOutputs(body, tokensaver.DefaultRTKConfig())

	if string(first) != string(second) {
		t.Fatalf("the cached bytes differ:\nfirst:  %s\nsecond: %s", first, second)
	}
	if firstOrig != secondOrig || firstSaved != secondSaved || firstPct != secondPct {
		t.Errorf("the cached accounting differs: %d/%d/%d vs %d/%d/%d",
			firstOrig, firstSaved, firstPct, secondOrig, secondSaved, secondPct)
	}
}

// A different body must not be served from the first body's entry.
func TestCompressToolOutputs_DifferentBodyIsNotServedFromTheCache(t *testing.T) {
	h := &ChatHandler{CompressionCache: tokensaver.NewCompressionCache(8, 0)}
	h.TokenSaver = newRTKTestConfig()

	body := compressionTestBody()
	other := []byte(`{"messages":[{"role":"user","content":"something else entirely"}]}`)

	h.compressToolOutputs(body, tokensaver.DefaultRTKConfig())
	_, _, _, _ = h.compressToolOutputs(other, tokensaver.DefaultRTKConfig())

	if h.CompressionCache.Len() != 2 {
		t.Errorf("the cache holds %d entries, want 2: a different body must not be folded into the first body's entry", h.CompressionCache.Len())
	}
}

// The compression itself must still happen: the cache is an accelerator, not
// a way to skip the work.
func TestCompressToolOutputs_StillCompressesTheBody(t *testing.T) {
	h := &ChatHandler{CompressionCache: tokensaver.NewCompressionCache(8, 0)}
	h.TokenSaver = newRTKTestConfig()

	body := compressionTestBody()
	out, _, saved, _ := h.compressToolOutputs(body, tokensaver.DefaultRTKConfig())
	if len(out) >= len(body) {
		t.Errorf("the compressed body is %d bytes, the original %d: nothing was compressed", len(out), len(body))
	}
	if saved <= 0 {
		t.Errorf("saved = %d, want a positive saving", saved)
	}
}

// A handler without a cache still compresses: the cache is optional.
func TestCompressToolOutputs_WorksWithoutACache(t *testing.T) {
	h := &ChatHandler{CompressionCache: nil}
	h.TokenSaver = newRTKTestConfig()

	body := compressionTestBody()
	out, _, _, _ := h.compressToolOutputs(body, tokensaver.DefaultRTKConfig())
	if len(out) >= len(body) {
		t.Errorf("the compressed body is %d bytes, the original %d: nothing was compressed", len(out), len(body))
	}
}

// newRTKTestConfig returns a token-saver config with RTK and dedup on, which
// is the configuration the compression cache exists for.
func newRTKTestConfig() *shared.TokenSaverConfig {
	cfg := &shared.TokenSaverConfig{}
	cfg.SetRTK(true)
	cfg.SetDedup(true)
	return cfg
}
