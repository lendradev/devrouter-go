package chat

import (
	"fmt"

	"9router/proxy/internal/log"
	"9router/proxy/internal/tokensaver"
)

// compressToolOutputs runs the two provider-independent compression stages -
// RTK's tool-output filter and the cross-turn dedup - and caches the result.
//
// The cache is the point. A failover chain hands the same body to every
// member in turn, so without it the compression cost was paid once per
// provider instead of once per request. On a long agent turn the body is a
// few hundred kilobytes of tool output, and compressing it took the better
// part of a second - so a chain of three dead providers spent two seconds
// recompressing a body nobody had received yet.
//
// What is cached is only these two stages. The compaction, the persona
// prompts and the headroom pass depend on the serving model and on the
// request's own context, and they are cheap, so they stay outside the cache
// and keep running per attempt.
func (h *ChatHandler) compressToolOutputs(body []byte) ([]byte, int, int, int) {
	rtkOn := h.TokenSaver.RTKEnabled()
	dedupOn := h.TokenSaver.DedupEnabled()
	if !rtkOn && !dedupOn {
		return body, 0, 0, 0
	}

	// The configuration is read here rather than by the caller, because a
	// caller that has neither RTK nor dedup on has no use for it - and
	// reading it copies two maps.
	rtkCfg := h.TokenSaver.RTKConfig()
	key := tokensaver.CompressionCacheKey(body, rtkCfg)
	if entry, ok := h.CompressionCache.Get(key); ok {
		// The bytes are the same ones the miss produced, and the accounting
		// is the same, so a cached attempt reports what the uncached one
		// reported.
		return entry.Compressed, entry.OrigTokens, entry.SavedTokens, entry.SavedPct
	}

	out := body
	var origTokens, savedTokens, savedPct int

	if rtkOn {
		if next, did := tokensaver.CompressMessagesWithConfig(out, rtkCfg); did {
			origTokens = len(out) / 4
			compressedTokens := len(next) / 4
			savedTokens = origTokens - compressedTokens
			savedPct = 0
			if origTokens > 0 {
				savedPct = (savedTokens * 100) / origTokens
			}
			log.Info(
				"token_saver", "RTK compressed tool output",
				"orig_est", origTokens,
				"compressed_est", compressedTokens,
				"saved_est", savedTokens,
				"saved_pct", fmt.Sprintf("%d%%", savedPct),
			)
			out = next
		}
	}
	if dedupOn {
		if next, did := tokensaver.DedupToolOutputs(out); did {
			nextOrig := len(out) / 4
			nextCompressed := len(next) / 4
			nextSaved := nextOrig - nextCompressed
			if nextSaved > 0 {
				// Dedup runs after RTK, so its saving stacks on the one
				// already measured - cumulative, matching what the provider
				// is about to be billed for (the headroom block below does
				// the same).
				if nextOrig > origTokens {
					origTokens = nextOrig
				}
				savedTokens += nextSaved
				if origTokens > 0 {
					savedPct = (savedTokens * 100) / origTokens
				}
				log.Info(
					"token_saver", "dedup folded repeated tool output",
					"orig_est", nextOrig,
					"compressed_est", nextCompressed,
					"saved_est", nextSaved,
					"total_saved_est", savedTokens,
					"saved_pct", fmt.Sprintf("%d%%", savedPct),
				)
			}
			out = next
		}
	}

	h.CompressionCache.Put(key, &tokensaver.CompressionCacheEntry{
		Compressed:  out,
		OrigTokens:  origTokens,
		SavedTokens: savedTokens,
		SavedPct:    savedPct,
	})
	return out, origTokens, savedTokens, savedPct
}
