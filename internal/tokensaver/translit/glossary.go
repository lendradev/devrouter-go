package translit

import (
	"sort"
	"strings"

	"github.com/samber/lo"
)

// The glossary pre-pass.
//
// A glossary entry maps a source phrase to the Latin rendering the operator
// prefers for it. The pre-pass replaces those phrases directly, with no model
// call and no tokens.
//
// This is the layer that makes the feature cheap in practice. The phrases that
// actually recur in a model's answers are few and repeat: a project name, a
// stock phrase, a term the operator always wants rendered the same way. Those
// are answered from the glossary, so a response whose foreign text is entirely
// covered by the glossary costs zero tokens and zero latency.
//
// Longest phrase first: a longer entry wins over a shorter entry that overlaps
// it, so a glossary holding both "的工具" and "的工具链" renders the longer
// phrase with its own entry.

// Glossary is a set of phrase replacements.
type Glossary struct {
	// entries maps a source phrase to its preferred Latin rendering.
	entries map[string]string
	// order holds the phrases longest first, so the first match wins.
	order []string
}

// NewGlossary builds a glossary from a phrase-to-rendering map.
//
// The map is copied: the caller may keep mutating its own copy, and the
// glossary must not change under it.
func NewGlossary(m map[string]string) *Glossary {
	g := &Glossary{entries: make(map[string]string, len(m))}
	for k, v := range m {
		if k == "" || v == "" {
			continue
		}
		g.entries[k] = v
	}
	g.order = lo.Keys(g.entries)
	// Longest first, then alphabetically, so the order does not depend on Go's
	// randomized map iteration: two phrases of the same length must resolve
	// the same way on every run.
	sort.Slice(g.order, func(i, j int) bool {
		if len(g.order[i]) != len(g.order[j]) {
			return len(g.order[i]) > len(g.order[j])
		}
		return g.order[i] < g.order[j]
	})
	return g
}

// Len returns how many entries the glossary holds.
func (g *Glossary) Len() int {
	if g == nil {
		return 0
	}
	return len(g.entries)
}

// Apply replaces every glossary phrase in the text.
//
// The result reports whether anything changed, so the caller knows whether the
// text was touched at all: a response the glossary fully covers counts as
// transliterated, and the client must be told it did not receive the original
// bytes.
func (g *Glossary) Apply(text string) (string, bool) {
	if g == nil || len(g.entries) == 0 || text == "" {
		return text, false
	}
	changed := false
	out := text
	for _, phrase := range g.order {
		if !strings.Contains(out, phrase) {
			continue
		}
		out = strings.ReplaceAll(out, phrase, g.entries[phrase])
		changed = true
	}
	return out, changed
}

// GlossarySpan is one phrase the glossary replaced inside a segment.
//
// The span is expressed in the coordinates of the segment's own text, so the
// caller can place it in the response without replacing the whole segment: a
// glossary that covers one phrase in a paragraph leaves the rest of the
// paragraph alone.
type GlossarySpan struct {
	// Segment is the index of the segment the phrase was found in.
	Segment int
	// Start and End are the byte offsets of the replaced phrase, inside that
	// segment's own text.
	Start int
	End   int
	// Text is the rendering that replaces the phrase.
	Text string
}

// ApplyToSegmentsSpans runs the glossary over the translatable prose
// segments and reports every replaced phrase.
//
// A segment that is not prose is left alone: the glossary is an operator's
// table of phrases, and a phrase that happens to appear inside a code block
// is code.
func (g *Glossary) ApplyToSegmentsSpans(segs []Segment) ([]GlossarySpan, bool) {
	if g == nil || len(g.entries) == 0 {
		return nil, false
	}
	var out []GlossarySpan
	for i := range segs {
		if !segs[i].Translatable || !segs[i].Kind.Translatable() {
			continue
		}
		for _, phrase := range g.order {
			text := segs[i].Text
			offset := 0
			for {
				idx := strings.Index(text[offset:], phrase)
				if idx < 0 {
					break
				}
				start := offset + idx
				end := start + len(phrase)
				out = append(out, GlossarySpan{
					Segment: i,
					Start:   start,
					End:     end,
					Text:    g.entries[phrase],
				})
				offset = end
				text = segs[i].Text
			}
		}
	}
	return out, len(out) > 0
}
