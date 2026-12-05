package chat

import (
	"context"
	"net/http"
	"strings"

	"9router/proxy/internal/log"
	"9router/proxy/internal/tokensaver/translit"
)

// The transliteration engine.
//
// It runs the layers in cost order and stops as early as it can:
//
//	DETECT  -> SEGMENT -> GLOSSARY -> CACHE -> MODEL
//
// The cache is consulted BEFORE any model call, every single time. That is the
// property the operator is paying for: a sentence is rendered once and served
// from the cache forever after, so a repeated answer costs no tokens at all.
//
// The engine is deliberately forgiving. Every failure below the model call
// leaves the text as it was, and a model call that fails leaves the mechanical
// rendering in place. A response is never dropped because transliteration had
// a problem.

// TransliterationHeader is the response header that tells the client the
// answer was transliterated.
//
// A header is the least invasive carrier: it works for all three wire formats
// (Anthropic Messages, OpenAI Chat Completions, OpenAI Responses) without
// changing the body any client has to parse, and it survives a stream, where
// the first byte may go out long before the answer is complete.
//
// The header is set only when the text was actually changed. A response that
// needed nothing carries no header, so the client cannot mistake an untouched
// answer for a transliterated one.
const TransliterationHeader = "X-9Router-Transliterated"

// TransliterationDisclaimer is the human-readable note attached to a
// transliterated response.
//
// It says what happened without overclaiming: the text was transliterated
// into Latin script and the original wording is preserved. It must NOT say the
// text was translated into another language, because it was not — the words
// are the same words in different letters.
const TransliterationDisclaimer = "Note: this response was transliterated into Latin script " +
	"(the original wording is preserved, only the letters were converted)."

// translitOutcome is the result of running the engine over one response.
type translitOutcome struct {
	// Replacements are the spans of the text that were rewritten.
	Replacements []translit.Replacement
	// Changed reports whether the text was actually altered. The disclaimer
	// attaches only when it was.
	Changed bool
	// Scripts names the scripts that were converted.
	Scripts string
	// ModelCalls counts the model requests that were made.
	ModelCalls int
	// CacheHits counts the segments served from the cache.
	CacheHits int
}

// transliterate runs the engine over a response body.
//
// The text is the response's plain text. The engine returns the spans it
// rewrote; when nothing needed changing, there are none.
func (h *ChatHandler) transliterate(ctx context.Context, cfg *translitConfig, text string) translitOutcome {
	out := translitOutcome{}
	if cfg == nil || !cfg.Enabled || text == "" {
		return out
	}
	// A transliteration call is a transliteration call: the adapter must never
	// transliterate its own output, or a model that answers in the source
	// script would start an unbounded loop.
	if isTranslitCall(ctx) {
		return out
	}
	// DETECT. A response with no letter from a non-Latin script is served
	// untouched, and this scan is the only cost it pays.
	if !translit.HasNonLatinLetters(text) {
		return out
	}
	if !translit.ContainsTranslatable(text) {
		return out
	}

	// SEGMENT. The blocks keep their code, their identifiers and their log
	// lines whole, so a code block survives byte for byte.
	segs := translit.Split(text)
	if len(segs) == 0 {
		return out
	}
	out.Scripts = translitScriptNames(segs)

	// GLOSSARY. The operator's phrases are replaced with no model call and no
	// latency. The replaced phrases are reported as spans: the segment's own
	// text is what the cache is keyed on and what the model is asked to
	// render, and a glossary-replaced phrase is neither.
	glossarySpans, glossaryChanged := cfg.Glossary.ApplyToSegmentsSpans(segs)
	if glossaryChanged {
		out.Changed = true
	}

	// CACHE then MODEL, per segment. The cache is consulted first, so a
	// segment that was rendered before costs nothing now.
	stats := &translitStats{}
	reps, calls, hits := h.translitSegmentsWithStats(ctx, cfg, segs, glossarySpans, stats)
	out.Replacements = append(glossarySpansAsReplacements(segs, glossarySpans), reps...)
	out.ModelCalls = calls
	out.CacheHits = hits
	if len(reps) > 0 {
		out.Changed = true
	}
	// One line per response that was touched. An operator who enabled the
	// adapter wants to see it working, and without this there is no way to
	// tell "the adapter did nothing" from "the adapter is not running".
	//
	// The stage counters are in the line because which stage answered is the
	// first thing an operator asks when the output looks wrong: a segment
	// the tables answered reads differently from one the model answered.
	if out.Changed {
		log.Info("translit", "response transliterated",
			"scripts", out.Scripts,
			"segments", len(segs),
			"replaced", len(out.Replacements),
			"model_calls", out.ModelCalls,
			"cache_hits", out.CacheHits,
			"model_rendered", stats.Model,
			"table_rendered", stats.Mechanical,
			"table_fallback", stats.Fallback,
			"glossary", glossaryChanged,
			"pool", strings.Join(cfg.Models, ","))
	}
	return out
}

// glossarySpansAsReplacements turns the glossary's per-segment spans into
// spans of the response text.
//
// A span's offsets are inside its own segment, so they are shifted by the
// segment's place in the response.
func glossarySpansAsReplacements(segs []translit.Segment, spans []translit.GlossarySpan) []translit.Replacement {
	var out []translit.Replacement
	// The spans are reported per segment, in the order the segments were
	// walked, so they are grouped by the segment they belong to.
	bySegment := make(map[int][]translit.GlossarySpan)
	for _, s := range spans {
		bySegment[s.Segment] = append(bySegment[s.Segment], s)
	}
	for i := range segs {
		for _, s := range bySegment[i] {
			out = append(out, translit.Replacement{
				Start: segs[i].Start + s.Start,
				End:   segs[i].Start + s.End,
				Text:  s.Text,
			})
		}
	}
	return out
}

// translitSegments resolves every segment, using the cache first and the
// model only for what the cache does not hold.
//
// It returns the spans that were rewritten. A segment the model could not
// improve on is left alone: the mechanical rendering is not written back
// unless the model produced a better one, because a per-character romanization
// of a whole paragraph reads worse than the original script for a reader who
// knows the script.
func (h *ChatHandler) translitSegments(ctx context.Context, cfg *translitConfig, segs []translit.Segment, glossary []translit.GlossarySpan) ([]translit.Replacement, int, int) {
	stats := &translitStats{}
	reps, calls, hits := h.translitSegmentsWithStats(ctx, cfg, segs, glossary, stats)
	return reps, calls, hits
}

// translitStats counts what each stage did, so the log can say which one
// answered.
type translitStats struct {
	// Mechanical is the segments the tables answered.
	Mechanical int
	// Fallback is the segments the model could not answer and the tables
	// answered instead.
	Fallback int
	// Model is the segments the model answered.
	Model int
}

// translitSegmentsWithStats resolves every segment, using the cache first and
// the model only for what the cache does not hold.
func (h *ChatHandler) translitSegmentsWithStats(ctx context.Context, cfg *translitConfig, segs []translit.Segment, glossary []translit.GlossarySpan, stats *translitStats) ([]translit.Replacement, int, int) {
	cache := h.translitCache()
	instruction := cfg.Instruction
	convention := string(cfg.Convention)

	// The pool is resolved before the cache lookup because the model is part
	// of the cache key: a rendering produced by model A must never be served
	// for a request that would have used model B.
	pool := h.translitPoolFor(cfg, 0)
	if len(pool) == 0 {
		return nil, 0, 0
	}
	model := pool[0]

	// Which segments still need the model. A segment that is not prose, or
	// that carries no translatable script, is already done — and a segment
	// the glossary covered is done too, because the glossary IS its rendering.
	covered := make(map[int]bool, len(glossary))
	for _, g := range glossary {
		covered[g.Segment] = true
	}
	rendered := make(map[int]string)
	var missing []int
	hits := 0
	for i, s := range segs {
		if !s.Translatable || !s.Kind.MayBeRendered(s.Text) {
			continue
		}
		if covered[i] {
			continue
		}
		// A STRAY LEAK inside a Latin sentence is the one case the tables
		// handle better than a model. The mechanical pass renders the
		// foreign runs and leaves the Latin ones byte for byte, while a
		// model asked to reproduce the sentence sometimes rewrites the
		// Latin around the stray character too.
		//
		// Everything else - a sentence written in another language - goes to
		// the model. The mechanical rendering of such a sentence is a run of
		// syllables with no words in them, and the tables cannot know where
		// one word ends and the next begins.
		if translit.RendersCleanly(s.Text, convention) {
			rendered[i] = translit.RenderMechanical(s.Text, convention)
			stats.Mechanical++
			continue
		}
		key := translit.CacheKey(s.Text, convention, model, instruction)
		entry, ok := cache.Get(key)
		if ok {
			// A cache hit is the rendering: no model call, no tokens.
			rendered[i] = entry.Rendering
			hits++
			continue
		}
		missing = append(missing, i)
	}
	if len(missing) == 0 {
		return translitBuildReplacements(segs, rendered), 0, hits
	}

	// MODEL. One batched call for every segment the cache did not hold.
	needModel := make(map[int]translit.Segment, len(missing))
	for _, idx := range missing {
		needModel[idx] = segs[idx]
	}
	calls := 0
	for attempt := 0; attempt < cfg.MaxAttempts && len(missing) > 0; attempt++ {
		// The pool is walked in order, so a dead model hands the call to the
		// next one.
		if attempt > 0 && attempt < len(pool) {
			model = pool[attempt]
		}
		calls++
		answered, ok := h.translitCallModel(ctx, cfg, model, needModel, missing)
		if !ok {
			break
		}
		var stillMissing []int
		for _, idx := range missing {
			answer, got := answered[idx]
			if !got || strings.TrimSpace(answer) == "" {
				stillMissing = append(stillMissing, idx)
				continue
			}
			// VERIFY. A rendering that still carries the original script did
			// not do its job, so the segment is retried on the next round.
			if translit.ContainsTranslatable(answer) {
				stillMissing = append(stillMissing, idx)
				continue
			}
			// A rendering that fell into a repetition loop is no better than
			// one that kept the original script: the client gets garbage
			// either way, so the segment is retried instead of cached.
			if translit.DegenerateOutput(answer) {
				stillMissing = append(stillMissing, idx)
				continue
			}
			rendered[idx] = answer
			stats.Model++
			cacheKey := translit.CacheKey(segs[idx].Text, convention, model, instruction)
			cache.Put(cacheKey, &translit.CacheEntry{Rendering: answer, Model: model})
		}
		missing = stillMissing
	}
	// FALLBACK. A segment the model could not answer - the pool was
	// unreachable, every attempt failed, or the answer was degenerate - is
	// served from the tables. It is a rough rendering, but it is Latin script
	// and it carries the original wording, which is more than the original
	// script would.
	for _, idx := range missing {
		text := segs[idx].Text
		if _, ok := rendered[idx]; ok {
			continue
		}
		rendered[idx] = translit.RenderMechanical(text, convention)
		stats.Fallback++
	}
	return translitBuildReplacements(segs, rendered), calls, hits
}

// translitBuildReplacements turns the resolved renderings into the spans that
// replace the original text.
//
// A segment with no rendering is left alone, so the client keeps the original
// bytes for a segment the model could not render.
func translitBuildReplacements(segs []translit.Segment, rendered map[int]string) []translit.Replacement {
	var reps []translit.Replacement
	for i, s := range segs {
		text, ok := rendered[i]
		if !ok || text == "" || text == s.Text {
			continue
		}
		reps = append(reps, translit.Replacement{Start: s.Start, End: s.End, Text: text})
	}
	return reps
}

// translitCache returns the shared rendering cache.
//
// The cache is process-wide because the renderings are process-wide, and
// because a sentence is rendered once and then served by every request that
// carries it: a per-request cache would never hit.
func (h *ChatHandler) translitCache() *translit.Cache {
	h.translitCacheOnce.Do(func() {
		h.translitCacheValue = translit.NewCache(translit.DefaultCacheEntries, translit.DefaultCacheTTL)
	})
	return h.translitCacheValue
}

// translitSetDisclaimer attaches the disclaimer to a response.
//
// It is only called when the text was actually changed. A response that needed
// nothing carries no disclaimer, so the client is never told about a
// transliteration that did not happen.
func translitSetDisclaimer(w http.ResponseWriter, scripts string) {
	w.Header().Set(TransliterationHeader, scripts)
	w.Header().Set("X-9Router-Transliteration-Notice", TransliterationDisclaimer)
}
