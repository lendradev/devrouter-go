package chat

import (
	"context"
	"fmt"
	"strings"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/tokensaver/translit"
)

// The transliteration adapter.
//
// An answer that arrives in a script English and Indonesian cannot be written
// in is converted into a Latin-script rendering of the SAME words. The meaning
// is never converted: a Russian answer comes back as Russian written in Latin
// letters, a Chinese answer as Chinese written in pinyin.
//
// The adapter is opt-in and scoped. The operator names the models that do the
// transliterating, and the models and combos whose answers may be touched. An
// answer from a model that is not named is served byte for byte.
//
// The layers, in the order the cost is paid:
//
//  1. DETECT  - is there a letter from a non-Latin script? A rune scan, no
//     tokens. This is what the common case pays: an answer already in English
//     or Indonesian costs one scan and nothing else.
//  2. SEGMENT - split into blocks, keep a code block whole, classify each
//     block. No tokens.
//  3. GLOSSARY - replace the operator's phrases directly. No tokens, no
//     latency. A response the glossary fully covers costs nothing at all.
//  4. CACHE   - a per-sentence lookup. A hit serves the stored rendering with
//     no model call and no tokens. This is checked BEFORE any model call,
//     every time, so a repeated sentence is never paid for twice.
//  5. MODEL   - only for what the layers above could not answer. One batched
//     call for the whole response, with a bounded retry per segment.
//
// The adapter never re-enters the combo fallback machinery: a transliteration
// call is a side operation, and it must not consume the business request's
// failover budget or rotate the combo.

// translitConfig is the resolved configuration for one request.
type translitConfig struct {
	// Enabled reports whether the adapter may touch this response at all.
	Enabled bool
	// Models is the pool of models that may perform the transliteration.
	Models []string
	// RoundRobin rotates through the pool.
	RoundRobin bool
	// Convention is the romanization convention.
	Convention translit.Convention
	// Instruction is the operator's instruction, already resolved against
	// the built-in default.
	Instruction string
	// Glossary is the operator's phrase table.
	Glossary *translit.Glossary
	// MaxAttempts bounds the retries of one segment.
	MaxAttempts int
}

// DefaultTransliterationAttempts bounds the retries of one segment whose
// rendering still carries the original script.
//
// The loop is bounded so a model that keeps answering in the source script
// cannot spin: after the last attempt the segment is served as the mechanical
// rendering it already has.
const DefaultTransliterationAttempts = 3

// translitSettings reads the adapter block from the settings row.
//
// The request's settings holder is used, so one request pays for the row
// exactly once no matter how many helpers ask for it. A read that fails
// leaves the adapter off: a transient database failure must not turn the
// operator's setting on or off by itself.
func (h *ChatHandler) translitSettings(ctx context.Context) *db.TransliterationAdapter {
	if h == nil || h.Repo == nil {
		return nil
	}
	settings := h.Repo.SettingsForRequest(ctx)
	if settings == nil {
		return nil
	}
	return settings.Transliteration
}

// translitConfigFor resolves the adapter configuration for one request.
//
// The requested model is what decides whether the answer may be touched. A
// combo name matches the combo list, a plain model id matches the model list,
// and a request that names neither is served untouched.
func (h *ChatHandler) translitConfigFor(ctx context.Context, requestedModel string) *translitConfig {
	adapter := h.translitSettings(ctx)
	if adapter == nil || !adapter.Enabled || len(adapter.Models) == 0 {
		return nil
	}
	if !translitTargetMatches(adapter, requestedModel) {
		return nil
	}
	attempts := adapter.MaxAttempts
	if attempts <= 0 {
		attempts = DefaultTransliterationAttempts
	}
	return &translitConfig{
		Enabled:     true,
		Models:      adapter.Models,
		RoundRobin:  adapter.RoundRobin,
		Convention:  translit.NormalizeConvention(adapter.Convention),
		Instruction: translit.InstructionFor(adapter.Instruction),
		Glossary:    translit.NewGlossary(adapter.Glossary),
		MaxAttempts: attempts,
	}
}

// translitTargetMatches reports whether the requested model is one the
// operator opted in.
//
// An empty target list means the operator enabled the adapter without naming
// the models it applies to, which is treated as "no target": the adapter
// stays dormant rather than rewriting every answer the gateway serves. The
// operator must name what they want touched.
func translitTargetMatches(adapter *db.TransliterationAdapter, requestedModel string) bool {
	if requestedModel == "" {
		return false
	}
	for _, m := range adapter.TargetCombos {
		if m == requestedModel {
			return true
		}
	}
	for _, m := range adapter.TargetModels {
		if m == requestedModel {
			return true
		}
	}
	return false
}

// translitModelPool returns the pool of models that may transliterate.
//
// The pool is filtered against the models the gateway can actually reach: an
// entry whose provider is neither a known provider nor a configured node is
// dropped, so a stale entry in the settings does not turn into a failed call
// on every response.
//
// A known provider is enough on its own: the free providers answer without a
// stored connection, so requiring a connection would drop the models the
// operator most likely wants to use.
func (h *ChatHandler) translitModelPool(cfg *translitConfig) []string {
	if cfg == nil || len(cfg.Models) == 0 {
		return nil
	}
	out := make([]string, 0, len(cfg.Models))
	for _, m := range cfg.Models {
		if m == "" {
			continue
		}
		if !h.translitModelReachable(m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// translitModelReachable reports whether the gateway can send a request to a
// pool entry.
//
// The entry is either a known provider, or a node the operator configured. A
// bare "provider/model" whose provider is neither would resolve to a provider
// the gateway has never heard of, and the call would fail on every response.
func (h *ChatHandler) translitModelReachable(entry string) bool {
	provider, _, ok := strings.Cut(entry, "/")
	if !ok {
		// A bare model id: it resolves through the alias and combo tables, so
		// the resolution walk is the check.
		return h.resolveModelEntry(context.Background(), entry) != nil
	}
	if _, known := providers.KnownProviders[provider]; known {
		return true
	}
	if h.Repo == nil {
		return false
	}
	node, _, err := h.Repo.GetProviderNodeByPrefix(provider)
	return err == nil && node != nil
}

// translitPoolFor selects the pool and the model for one call, falling back
// through the pool when a model fails.
//
// A dead translation model must not break the feature, which is the reason the
// pool exists at all: the next model in the pool takes the call.
func (h *ChatHandler) translitPoolFor(cfg *translitConfig, index int) []string {
	pool := h.translitModelPool(cfg)
	if len(pool) == 0 {
		return nil
	}
	if !cfg.RoundRobin {
		return pool
	}
	// Rotate the pool so the round robin starts at the model the index names.
	rotated := make([]string, 0, len(pool))
	for i := range pool {
		rotated = append(rotated, pool[(index+i)%len(pool)])
	}
	return rotated
}

// translitContextKey marks a request as one the transliteration adapter made.
//
// The marker is what keeps the feature from calling itself: the
// transliteration call goes through the same forward path as any other
// request, so without the marker a foreign-script answer from the
// transliteration model would be transliterated again, forever.
type translitContextKey struct{}

// withTranslitCall marks a context as belonging to a transliteration call.
func withTranslitCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, translitContextKey{}, true)
}

// isTranslitCall reports whether the request is a transliteration call.
func isTranslitCall(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(translitContextKey{}).(bool)
	return v
}

// translitScriptNames names the scripts in a set of segments, for the log line
// and the disclaimer.
func translitScriptNames(segs []translit.Segment) string {
	seen := make(map[translit.Script]bool)
	var order []translit.Script
	for _, s := range segs {
		for _, sc := range s.Scripts {
			if !seen[sc] {
				seen[sc] = true
				order = append(order, sc)
			}
		}
	}
	return translit.ScriptNames(order)
}

// translitProviderFor resolves the provider and model behind a pool entry.
//
// The entry may be a bare model id or a "provider/model" pair; the pair is
// what the forward path needs.
func (h *ChatHandler) translitProviderFor(ctx context.Context, entry string) (string, string, bool) {
	info := h.resolveModelEntry(ctx, entry)
	if info == nil {
		return "", "", false
	}
	return info.Provider, info.Model, true
}

// translitRequestBody builds the request sent to the transliteration model.
//
// The prompt asks for a rendering, not a translation. That distinction is the
// whole point: a model that "helpfully" turned a Russian sentence into English
// would destroy the content, which is a different feature.
//
// Every block carries its mechanical draft. The draft is what a naive
// per-character romanization produces: the right letters, in the wrong places.
// Without it the model has to romanize from scratch, and it does that worse
// than the table does - a wrong word boundary is baked in before anybody can
// correct it. With it the model only has to find where the words begin and
// end, which is the part a language model is actually good at.
func translitRequestBody(model, instruction string, segments []translit.Segment) map[string]any {
	// The format is deliberately plain. An instruction-following model of any
	// kind has to be able to read it, and the obvious way to write it - a
	// labelled block per segment - is the way an instruct model answers with
	// the request itself. A numbered list with the two parts separated by a
	// tag reads the same to a person and to a model, and it is a form the
	// model has no reason to echo.
	var numbered strings.Builder
	for i, s := range segments {
		numbered.WriteString(fmt.Sprintf(
			"<block index=\"%d\">\n<original>%s</original>\n<romanized>%s</romanized>\n</block>\n",
			i+1, s.Text, translit.Romanize(s.Text)))
	}
	user := fmt.Sprintf(
		"Task: return a corrected Romanized version of each of the %d blocks below.\n"+
			"A block holds the original text and a Romanized version of it. The Romanized "+
			"version was produced mechanically, so its word boundaries and spacing may be wrong. "+
			"Return it with those corrected so it reads the way a speaker of that language "+
			"would write it. Keep the wording, the language, and the meaning of the original "+
			"exactly.\n\n%s\n"+
			"Output format: return only the %d corrected renderings, in the same order, "+
			"separated by a blank line. Write nothing else: no index, no tag, no explanation, "+
			"no code fence. A block whose original is already in Latin script is returned unchanged.",
		len(segments), numbered.String(), len(segments))
	return map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{"role": "system", "content": instruction},
			map[string]any{"role": "user", "content": user},
		},
		"stream": false,
	}
}
