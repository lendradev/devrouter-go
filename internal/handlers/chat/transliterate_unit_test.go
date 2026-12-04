package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/tokensaver/translit"
)

// TestTranslitCallDoesNotReenter proves the recursion guard: the
// transliteration call is never itself transliterated.
func TestTranslitCallDoesNotReenter(t *testing.T) {
	if !isTranslitCall(withTranslitCall(context.Background())) {
		t.Fatal("the marker must be readable")
	}
	if isTranslitCall(context.Background()) {
		t.Fatal("an ordinary request must not carry the marker")
	}
}

// TestTranslitForwardReadsTheAnswer proves the answer extraction reads the
// assistant text out of a Chat Completions body.
func TestTranslitForwardReadsTheAnswer(t *testing.T) {
	body := []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"qian mian"},"finish_reason":"stop"}]}`)
	if got := extractPanelText(body); got != "qian mian" {
		t.Fatalf("extractPanelText = %q", got)
	}
}

// TestTranslitSplitAnswer covers the batched answer's framing: the model
// answers with numbered blocks, and they are split back apart.
func TestTranslitSplitAnswer(t *testing.T) {
	answer := "--- 1 ---\nqian mian\n\n--- 2 ---\nqian mian de\n"
	parts := translitSplitAnswer(answer, 2)
	if len(parts) != 2 {
		t.Fatalf("got %d parts, want 2: %#v", len(parts), parts)
	}
	if parts[0] != "qian mian" || parts[1] != "qian mian de" {
		t.Fatalf("parts = %#v", parts)
	}
}

// TestTranslitSplitAnswerRejectsUnexpectedShape proves an answer the gateway
// cannot split is not used: a model that ignored the numbering must not be
// able to shift a rendering onto the wrong segment.
//
// An answer with no marker at all yields nothing, so no segment is matched
// to it. An answer that carries SOME markers yields those blocks: the ones
// it did answer are rendered and the rest are retried.
func TestTranslitSplitAnswerRejectsUnexpectedShape(t *testing.T) {
	answer := "just one blob"
	parts := translitSplitAnswer(answer, 2)
	if len(parts) != 0 {
		t.Fatalf("got %d parts, want 0: %#v", len(parts), parts)
	}
	// The first marker is there and the second is not: the first block is
	// usable and the second is simply missing.
	partial := translitSplitAnswer("--- 1 ---\nfirst\n--- 2 ---\nsecond", 3)
	if len(partial) != 2 {
		t.Fatalf("got %d parts, want 2: %#v", len(partial), partial)
	}
	if partial[0] != "first" || partial[1] != "second" {
		t.Fatalf("parts = %#v", partial)
	}
}

// TestTranslitModelPoolExcludesUnresolvable proves a stale entry in the
// settings does not turn into a failed call on every response.
func TestTranslitModelPoolExcludesUnresolvable(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	handler := NewChatHandler(repo)
	cfg := &translitConfig{Enabled: true, Models: []string{"groq/qwen3-32b", "nonexistent-provider/nope"}}
	pool := handler.translitModelPool(cfg)
	if len(pool) != 1 || pool[0] != "groq/qwen3-32b" {
		t.Fatalf("pool = %#v", pool)
	}
}

// TestTranslitRequestBodyAsksForRendering proves the prompt asks for a
// rendering and not a translation: a model that translated the text would
// destroy the content.
func TestTranslitRequestBodyAsksForRendering(t *testing.T) {
	body := translitRequestBody("m", translit.DefaultInstruction, []translit.Segment{
		{Text: "前面的调用链断了", Kind: translit.KindProse, Translatable: true},
	})
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %#v", body["messages"])
	}
	system, _ := messages[0].(map[string]any)
	systemText, _ := system["content"].(string)
	if !strings.Contains(systemText, "not") || !strings.Contains(strings.ToLower(systemText), "translate") {
		t.Fatalf("the instruction must forbid translation: %q", systemText)
	}
	user, _ := messages[1].(map[string]any)
	userText, _ := user["content"].(string)
	if !strings.Contains(userText, "前面的调用链断了") {
		t.Fatalf("the segment is missing from the request: %q", userText)
	}
	if !strings.Contains(userText, "--- 1 ---") {
		t.Fatalf("the numbered marker is missing: %q", userText)
	}
}

// TestTranslitTapRewritesChatCompletionsJSON proves the tap rewrites the text
// of a Chat Completions body and leaves the rest of it alone.
func TestTranslitTapRewritesChatCompletionsJSON(t *testing.T) {
	body := []byte(`{"id":"chatcmpl-1","object":"chat.completion","model":"deepseek-chat","choices":[{"index":0,"message":{"role":"assistant","content":"前面的调用链断了"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`)

	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("fixture is not JSON: %v", err)
	}
	collected := collectJSONText(doc)
	if len(collected) != 1 {
		t.Fatalf("collected %d text fields, want 1", len(collected))
	}
	if collected[0].value != "前面的调用链断了" {
		t.Fatalf("collected %q", collected[0].value)
	}
	// The write must put the rendering back into the same field.
	setJSONText(collected, []string{"qian mian de diao yong lian duan le"})
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out := string(encoded)
	if !strings.Contains(out, "qian mian de diao yong lian duan le") {
		t.Fatalf("the rendering was not written back: %s", out)
	}
	if !strings.Contains(out, `"finish_reason":"stop"`) {
		t.Fatalf("the rest of the body was not preserved: %s", out)
	}
	if !strings.Contains(out, `"prompt_tokens":1`) {
		t.Fatalf("the usage was not preserved: %s", out)
	}
}

// TestTranslitTapCollectsAnthropicMessageText proves the collector finds the
// text of an Anthropic Messages body, whose content is a list of blocks.
func TestTranslitTapCollectsAnthropicMessageText(t *testing.T) {
	body := []byte(`{"type":"message","role":"assistant","content":[{"type":"text","text":"前面的调用链断了"}]}`)
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("fixture is not JSON: %v", err)
	}
	collected := collectJSONText(doc)
	if len(collected) != 1 {
		t.Fatalf("collected %d text fields, want 1", len(collected))
	}
	if collected[0].value != "前面的调用链断了" {
		t.Fatalf("collected %q", collected[0].value)
	}
}

// TestTranslitTapCollectsOpenAIStreamDelta proves the collector finds the text
// of an OpenAI stream delta, which is the shape every frame carries.
func TestTranslitTapCollectsOpenAIStreamDelta(t *testing.T) {
	payload := []byte(`{"choices":[{"index":0,"delta":{"content":"前面的调用链断了"}}]}`)
	if got := ssePayloadText(payload); got != "前面的调用链断了" {
		t.Fatalf("ssePayloadText = %q", got)
	}
}

// TestTranslitApplyRangeCoversTheSentenceOnce proves a sentence that
// straddles two frames is rendered once, in the frame it starts in.
func TestTranslitApplyRangeCoversTheSentenceOnce(t *testing.T) {
	// The sentence spans offsets 6..14 of the ORIGINAL, the frames split at 9.
	original := "hello 前面的调用链断了 world"
	reps := []translit.Replacement{{Start: 6, End: 14, Text: "qian mian de"}}
	first := translit.ApplyRange(original, reps, 0, 9)
	second := translit.ApplyRange(original, reps, 9, len(original))
	if strings.Contains(first, "qian mian de") && strings.Contains(second, "qian mian de") {
		t.Fatalf("the rendering was duplicated: %q / %q", first, second)
	}
	if !strings.Contains(first+second, "qian mian de") {
		t.Fatalf("the rendering was lost: %q / %q", first, second)
	}
}
