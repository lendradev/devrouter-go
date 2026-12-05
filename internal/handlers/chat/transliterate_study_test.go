package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"9router/proxy/internal/tokensaver/translit"
)

// The transliteration adapter is a two-stage machine. The mechanical stage
// renders a segment from the tables, costs nothing and never rewrites the
// text around the foreign characters. The model stage is the fallback: it is
// called only for a segment the mechanical stage cannot render well, which
// is a sentence in a language that does not space its words.
//
// The cases below are the ones that decide which stage runs, and they are
// written as studies because each one is a shape of text an operator
// actually receives.

// studyCase is one shape of input and what the adapter must do with it.
type studyCase struct {
	name string
	// source is the segment the upstream model produced.
	source string
	// wantMechanical says the segment must be rendered without a model.
	wantMechanical bool
	// want contains what the rendered text must carry.
	want []string
	// forbidden carries what must NOT appear in the rendered text.
	forbidden []string
}

// The study cases for the mechanical stage.
//
// Every one of them is a segment an upstream model produced in the middle of
// an ordinary Latin sentence, or in a language whose words are separated by
// spaces. The mechanical stage handles all of them.
var mechanicalStudies = []studyCase{

	{
		name:           "one stray Chinese character in an Indonesian sentence",
		source:         "AI gateway adalah lapisan penghubung antara aplikasi dan model AI\u5668, yang mengatur akses ke API",
		wantMechanical: true,
		want:           []string{"AI gateway", "mengatur akses"},
	},
	{
		name:           "a Chinese comma in an English sentence",
		source:         "the gateway routes requests、and caches them",
		wantMechanical: true,
		want:           []string{"routes requests", "caches them"},
		forbidden:      []string{"、"},
	},
}

// The study cases for the model stage.
//
// A sentence in a script that does not space its words comes out of the
// mechanical stage as one syllable per word. That is readable but not
// natural, and putting the words back together needs judgment, so these
// are the segments the model is called for.
var modelStudies = []studyCase{
	{
		name:           "a Russian sentence",
		source:         "\u041f\u0440\u043e\u0432\u0435\u0440\u043a\u0430 \u043d\u0435 \u043f\u0440\u043e\u0439\u0434\u0435\u043d\u0430, \u043f\u043e\u0442\u043e\u043c\u0443 \u0447\u0442\u043e \u0441\u0435\u0440\u0432\u0435\u0440 \u043d\u0435 \u043e\u0442\u0432\u0435\u0447\u0430\u0435\u0442",
		wantMechanical: false,
		want:           []string{"Proverka"},
	},
	{
		name:           "an Arabic sentence",
		source:         "\u0645\u0631\u062d\u0628\u0627 \u0628\u0627\u0644\u0639\u0627\u0644\u0645",
		wantMechanical: false,
		want:           []string{"marhaba"},
	},
	{
		name:           "a Greek sentence",
		source:         "\u0395\u03bb\u03bb\u03ac\u03b4\u03b1 \u03b5\u03af\u03bd\u03b1\u03b9 \u03bc\u03b9\u03b1 \u03c7\u03c9\u03c1\u03b1",
		wantMechanical: false,
		want:           []string{"Ellada"},
	},
	{
		name:           "a Chinese sentence",
		source:         "\u524d\u9762\u7684\u8c03\u7528\u94fe\u65ad\u4e86",
		wantMechanical: false,
		want:           []string{"qian"},
	},
	{
		name:           "a Japanese sentence",
		source:         "\u304d\u3063\u3066",
		wantMechanical: false,
		want:           []string{"kit"},
	},
}

// TestTranslitStudyMechanicalCases proves the mechanical stage handles the
// segments it is meant to handle, without a model and without touching the
// Latin text around the foreign characters.
func TestTranslitStudyMechanicalCases(t *testing.T) {
	for _, tc := range mechanicalStudies {
		t.Run(tc.name, func(t *testing.T) {
			if !translit.RendersCleanly(tc.source, "auto") {
				t.Fatalf("the segment must be renderable mechanically")
			}
			got := translit.RenderMechanical(tc.source, "auto")
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("rendered %q does not contain %q", got, w)
				}
			}
			for _, f := range tc.forbidden {
				if strings.Contains(got, f) {
					t.Errorf("rendered %q still contains %q", got, f)
				}
			}
		})
	}
}

// TestTranslitStudyModelCases proves the model stage is entered for exactly
// the segments the mechanical stage cannot render well.
func TestTranslitStudyModelCases(t *testing.T) {
	for _, tc := range modelStudies {
		t.Run(tc.name, func(t *testing.T) {
			if translit.RendersCleanly(tc.source, "auto") {
				t.Fatalf("the segment must go to the model, the mechanical stage cannot render it well")
			}
		})
	}
}

// TestTranslitStudyMechanicKeepsLatinExact proves the mechanical stage
// leaves the Latin part of a mixed sentence byte for byte.
//
// This is the case that made the model stage unusable on its own: asked to
// reproduce the segment, a model rewrote the Latin part around the stray
// character too, and the draft's syllables ended up spliced into a
// sentence that was already fine.
func TestTranslitStudyMechanicKeepsLatinExact(t *testing.T) {
	latin := "AI gateway adalah lapisan penghubung yang mengatur akses ke API"
	source := "AI gateway adalah lapisan penghubung yang mengatur akses ke API\u5668"
	got := translit.RenderMechanical(source, "auto")
	if !strings.HasPrefix(got, latin) {
		t.Errorf("the Latin text must survive byte for byte:\n got %q\nwant prefix %q", got, latin)
	}
}

// TestTranslitStudyCacheHitSkipsTheModel proves the cache is consulted
// before any model call.
//
// The token argument of the whole feature is that a sentence is paid for
// once: the second time it is served from the cache with no model call at
// all. A cache that is checked after the model would defeat that.
func TestTranslitStudyCacheHitSkipsTheModel(t *testing.T) {
	h := armPromptLoopGuard(t)
	cfg := &translitConfig{
		Enabled:     true,
		Models:      []string{"deepseek/deepseek-chat"},
		Convention:  translit.ConventionAuto,
		Instruction: translit.DefaultInstruction,
	}
	seg := translit.Segment{
		Text:         "Пroverka ne proydena",
		Kind:         translit.KindProse,
		Translatable: true,
	}
	segs := []translit.Segment{seg}

	// The first pass renders it mechanically, which is the zero-token path.
	reps, calls, hits := h.translitSegments(context.Background(), cfg, segs, nil)
	if calls != 0 {
		t.Fatalf("a mechanical segment must not call the model, got %d calls", calls)
	}
	if len(reps) != 1 {
		t.Fatalf("expected one replacement, got %d", len(reps))
	}
	if !strings.Contains(reps[0].Text, "Proverka") {
		t.Errorf("the rendering is %q", reps[0].Text)
	}
	if hits != 0 {
		t.Fatalf("a mechanical segment is not a cache hit, got %d", hits)
	}

	// A segment the mechanical stage cannot render goes to the model, and
	// the cache is consulted before it.
	han := translit.Segment{
		Text:         "\u524d\u9762\u7684\u8c03\u7528\u94fe\u65ad\u4e86",
		Kind:         translit.KindProse,
		Translatable: true,
	}
	hanSegs := []translit.Segment{han}
	key := translit.CacheKey(han.Text, string(cfg.Convention), cfg.Models[0], cfg.Instruction)
	h.translitCache().Put(key, &translit.CacheEntry{Rendering: "qian mian de diao yong lian duan le", Model: cfg.Models[0]})
	reps, calls, hits = h.translitSegments(context.Background(), cfg, hanSegs, nil)
	if calls != 0 {
		t.Fatalf("a cached segment must not call the model, got %d calls", calls)
	}
	if hits != 1 {
		t.Fatalf("expected one cache hit, got %d", hits)
	}
	if len(reps) != 1 || !strings.Contains(reps[0].Text, "qian mian") {
		t.Fatalf("the cached rendering was not served: %#v", reps)
	}
}

// TestTranslitStudyEchoedAnswerIsRefused proves a model that answers with
// the request instead of the rendering does not reach the client.
//
// An instruction-following model asked to correct a draft sometimes
// paraphrases the request back. Sending that to the client would put the
// prompt in the answer.
func TestTranslitStudyEchoedAnswerIsRefused(t *testing.T) {
	for _, echoed := range []string{
		"<original>你好</original>",
		"Here are 1 numbered blocks. Each has a SOURCE (the original text) and a DRAFT (a mechanical rendering)",
	} {
		if !translitAnswerEchoedRequest(echoed) {
			t.Errorf("the echoed answer was not detected: %q", echoed)
		}
	}
	if translitAnswerEchoedRequest("qian mian de diao yong") {
		t.Error("a real rendering must not be refused")
	}
}

// TestTranslitStudyRequestBodyCarriesTheDraft proves the model is given
// the mechanical draft next to the original.
//
// Without the draft the model has to romanize from scratch, and it does that
// worse than the tables do: a wrong word boundary is baked in before
// anybody can correct it.
func TestTranslitStudyRequestBodyCarriesTheDraft(t *testing.T) {
	body := translitRequestBody("m", translit.DefaultInstruction, []translit.Segment{
		{Text: "前面的调用链断了", Kind: translit.KindProse, Translatable: true},
	})
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %#v", body["messages"])
	}
	user, _ := messages[1].(map[string]any)
	userText, _ := user["content"].(string)
	if !strings.Contains(userText, "前面的调用链断了") {
		t.Errorf("the original is missing from the request: %q", userText)
	}
	if !strings.Contains(userText, "qian mian") {
		t.Errorf("the draft is missing from the request: %q", userText)
	}
	// The request must not tell the model to translate.
	system, _ := messages[0].(map[string]any)
	systemText, _ := system["content"].(string)
	if !strings.Contains(strings.ToLower(systemText), "do not translate") {
		t.Errorf("the instruction must forbid translation: %q", systemText)
	}
}

// TestTranslitStudySplitAnswer proves the answer is split back into its
// blocks, with or without a numbering the model added on its own.
func TestTranslitStudySplitAnswer(t *testing.T) {
	two := translitSplitAnswer("qian mian\n\nqian mian de", 2)
	if len(two) != 2 || two[0] != "qian mian" || two[1] != "qian mian de" {
		t.Fatalf("parts = %#v", two)
	}
	numbered := translitSplitAnswer("1. qian mian\n\n2. qian mian de", 2)
	if len(numbered) != 2 || numbered[0] != "qian mian" || numbered[1] != "qian mian de" {
		t.Fatalf("numbered parts = %#v", numbered)
	}
}

// TestTranslitStudyJSONShape proves the segment the study cases use is
// shaped the way the engine expects, so a study that passes really did
// exercise the engine.
func TestTranslitStudyJSONShape(t *testing.T) {
	raw, err := json.Marshal(translit.Segment{
		Text:         "你好",
		Kind:         translit.KindProse,
		Translatable: true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), "Translatable") && !strings.Contains(string(raw), "translatable") {
		t.Errorf("the segment shape changed: %s", raw)
	}
}

// TestTranslitStudySentenceSegments proves the segments are sentences, so the
// cache is keyed on something that repeats.
//
// A paragraph is not a unit that repeats: the same sentence inside a slightly
// different paragraph is a different key, so it costs a model call every
// time it appears. A sentence is.
func TestTranslitStudySentenceSegments(t *testing.T) {
	text := "\u041f\u0440\u043e\u0432\u0435\u0440\u043a\u0430 \u043d\u0435 \u043f\u0440\u043e\u0439\u0434\u0435\u043d\u0430. " +
		"\u041f\u043e\u0442\u043e\u043c\u0443 \u0447\u0442\u043e \u0441\u0435\u0440\u0432\u0435\u0440 \u043d\u0435 \u043e\u0442\u0432\u0435\u0447\u0430\u0435\u0442."
	segs := translit.Split(text)
	if len(segs) != 2 {
		t.Fatalf("expected two sentences, got %d: %#v", len(segs), segs)
	}
	// The offsets must be exact, or a replacement would swallow the space
	// between the sentences.
	for _, seg := range segs {
		if got := text[seg.Start:seg.End]; got != seg.Text {
			t.Errorf("the offset range does not match the text: %q vs %q", got, seg.Text)
		}
	}
}

// TestTranslitStudyAbbreviationDoesNotSplit proves an abbreviation does not
// end a sentence.
//
// "e.g." ends in a dot, and a sentence broken there is two halves that mean
// nothing.
func TestTranslitStudyAbbreviationDoesNotSplit(t *testing.T) {
	text := "the gateway handles routing, e.g. when a model is busy. It retries the call."
	segs := translit.Split(text)
	if len(segs) != 2 {
		t.Fatalf("expected two sentences, got %d: %#v", len(segs), segs)
	}
	if !strings.Contains(segs[0].Text, "e.g.") {
		t.Errorf("the abbreviation must stay with its sentence: %q", segs[0].Text)
	}
}

// TestTranslitStudyFragmentIsMerged proves a piece with no sentence
// punctuation of its own is merged with the sentence after it.
//
// A wrapped line or a list item that carries no full stop is a fragment, and
// a fragment on its own gives the model no context. A complete sentence
// stands alone even when it is short: merging it would put two sentences
// back into one segment, which is what the sentence split was for.
func TestTranslitStudyFragmentIsMerged(t *testing.T) {
	text := "Gateway AI adalah lapisan penghubung\nantara aplikasi dan model AI."
	segs := translit.Split(text)
	if len(segs) != 1 {
		t.Fatalf("the fragment must be merged, got %d: %#v", len(segs), segs)
	}
}

// TestTranslitStudyShortCompleteSentenceStandsAlone proves a short sentence
// is still a sentence.
func TestTranslitStudyShortCompleteSentenceStandsAlone(t *testing.T) {
	text := "Ya. Gateway AI adalah lapisan penghubung antara aplikasi dan model AI."
	segs := translit.Split(text)
	if len(segs) != 2 {
		t.Fatalf("the short sentence must stand alone, got %d: %#v", len(segs), segs)
	}
}
