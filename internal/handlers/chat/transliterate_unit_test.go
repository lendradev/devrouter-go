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
// TestTranslitSplitAnswerRejectsUnexpectedShape proves an answer the gateway
// cannot split is not used: a model that ignored the numbering must not be
// able to shift a rendering onto the wrong segment.
//
// An answer with no marker at all yields nothing, so no segment is matched
// to it. An answer that carries SOME markers yields those blocks: the ones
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
	if !strings.Contains(userText, "<original>") {
		t.Fatalf("the block tag is missing: %q", userText)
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

// A model that answers with the request instead of the rendering would put
// the prompt in the client's answer, so it has to be refused.
func TestTranslitAnswerEchoedRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want bool
	}{
		{"the markers came back", "--- 1 ---\nSOURCE:\n你好\nDRAFT:\nni hao", true},
		{"the request was paraphrased", "Here are 1 numbered blocks. Each has a SOURCE (the original text) and a DRAFT (a mechanical rendering)", true},
		{"a real rendering", "ni hao shi jie", false},
		{"a rendering that mentions both words in lower case", "the draft mentions the source", false},
	} {
		if got := translitAnswerEchoedRequest(tc.in); got != tc.want {
			t.Errorf("%s: translitAnswerEchoedRequest(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

// A thinking block is model-visible output: a client that displays the
// reasoning would show the unrendered script. The block must be rewritten
// like any other text.
func TestTranslitCollectsTheThinkingText(t *testing.T) {
	doc := map[string]any{
		"content": []any{
			map[string]any{
				"type":      "thinking",
				"thinking":  "前面的调用链断了",
				"signature": "ErUBCkYIBxgCKkBk0IlDbz...",
			},
			map[string]any{
				"type": "text",
				"text": "前面的调用链断了",
			},
		},
	}
	fields := collectJSONText(doc)
	if len(fields) != 2 {
		t.Fatalf("expected the thinking and the text, got %d: %#v", len(fields), fields)
	}
	if fields[0].key != "thinking" {
		t.Errorf("the thinking text was not collected first: %#v", fields[0])
	}
}

// A rendered thinking block loses its signature: the signature covers the
// text the upstream produced, and a rendering is not that text any more.
func TestTranslitRenderedThinkingLosesItsSignature(t *testing.T) {
	holder := map[string]any{
		"type":      "thinking",
		"thinking":  "前面的调用链断了",
		"signature": "ErUBCkYIBxgCKkBk0IlDbz...",
	}
	fields := []jsonTextField{{holder: holder, key: "thinking", value: "前面的调用链断了"}}
	setJSONText(fields, []string{"qian mian de diao yong lian duan le"})
	if _, ok := holder["signature"]; ok {
		t.Errorf("the stale signature was kept: %#v", holder)
	}
	if holder["thinking"] != "qian mian de diao yong lian duan le" {
		t.Errorf("the rendering was not written: %#v", holder)
	}
}

// An untouched thinking block keeps its signature. The signature is only
// dropped when the text was actually rewritten.
func TestTranslitUnchangedThinkingKeepsItsSignature(t *testing.T) {
	holder := map[string]any{
		"type":      "thinking",
		"thinking":  "前面的调用链断了",
		"signature": "ErUBCkYIBxgCKkBk0IlDbz...",
	}
	fields := []jsonTextField{{holder: holder, key: "thinking", value: "前面的调用链断了"}}
	setJSONText(fields, []string{"前面的调用链断了"})
	if _, ok := holder["signature"]; !ok {
		t.Errorf("the signature was dropped from an unchanged block: %#v", holder)
	}
}

// A frame that carries more than one text field must get the rendering
// distributed over the fields, by their original lengths.
//
// Writing the whole rendering into the first field emptied the second one,
// and the answer the client read was only half of what the model said.
func TestTranslitSSEFrameWithTwoTextFields(t *testing.T) {
	fields := [][]byte{[]byte(`{"content":"AAAA","text":"BBBB"}`)}
	original := []string{"AAAA", "BBBB"}
	got := replaceSSEPayloadText(fields, original, "one two three four")
	var doc map[string]any
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	content, _ := doc["content"].(string)
	text, _ := doc["text"].(string)
	if content == "" || text == "" {
		t.Fatalf("a field was emptied: %#v", doc)
	}
	if content+text != "one two three four" {
		t.Errorf("the rendering was not distributed: %q + %q", content, text)
	}
}

// A frame with one text field gets the whole rendering. This is the case
// that every real Anthropic and OpenAI frame hits.
func TestTranslitSSEFrameWithOneTextField(t *testing.T) {
	fields := [][]byte{[]byte(`{"delta":{"type":"text_delta","text":"hello"}}`)}
	got := replaceSSEPayloadText(fields, []string{"hello"}, "qian mian")
	if !strings.Contains(string(got), "qian mian") {
		t.Errorf("the rendering was not written: %s", got)
	}
}

// A stream event that repeats the whole text is not new text.
//
// The Responses stream sends the answer as deltas and then repeats it whole
// in a "done" event. Collecting both counted the answer twice, and the
// offsets after the deltas were wrong - which is how a foreign character
// reached the client through the streaming path.
func TestTranslitIgnoresRepeatingDoneEvents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		want    string
	}{
		{
			"the output text delta",
			`{"type":"response.output_text.delta","delta":"你好世界"}`,
			"你好世界",
		},
		{
			"the output text done repeats it",
			`{"type":"response.output_text.done","text":"你好世界"}`,
			"",
		},
		{
			"the reasoning delta",
			`{"type":"response.reasoning_summary_text.delta","delta":"内部设备"}`,
			"内部设备",
		},
		{
			"the reasoning done repeats it",
			`{"type":"response.reasoning_summary_text.done","text":"内部设备"}`,
			"",
		},
		{
			"the content part done carries nothing",
			`{"type":"response.content_part.done","item_id":"i1"}`,
			"",
		},
	} {
		text, _ := ssePayloadTextParts([]byte(tc.payload))
		if text != tc.want {
			t.Errorf("%s: ssePayloadTextParts = %q, want %q", tc.name, text, tc.want)
		}
	}
}

// The whole stream of the Responses shape is collected once, not twice.
func TestTranslitCollectsAResponsesStreamOnce(t *testing.T) {
	events := []string{
		`{"type":"response.output_text.delta","delta":"前面"}`,
		`{"type":"response.output_text.delta","delta":"的调用"}`,
		`{"type":"response.output_text.done","text":"前面的调用"}`,
		`{"type":"response.completed","response":{"output":[]}}`,
	}
	var joined string
	for _, e := range events {
		text, _ := ssePayloadTextParts([]byte(e))
		joined += text
	}
	if joined != "前面的调用" {
		t.Errorf("the stream text = %q, want it once", joined)
	}
}
