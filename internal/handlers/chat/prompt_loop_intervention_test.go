package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/db"
)

// armPromptLoopGuard builds a handler whose guard is switched on.
//
// The guard is off by default: a false positive on a legitimate client stops
// a turn that would have worked, and only the operator can judge that risk.
func armPromptLoopGuard(t *testing.T) *ChatHandler {
	t.Helper()
	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	repo := db.NewRepo(database)
	if err := repo.UpdateSettingsRaw(map[string]any{"promptLoopGuardEnabled": true}); err != nil {
		t.Fatalf("arm the guard: %v", err)
	}
	return NewChatHandler(repo)
}

// repeatedPrompts builds a history of the same prompt repeated n times.
func repeatedPrompts(n int, text string) []map[string]any {
	msgs := make([]map[string]any, 0, n*2)
	for i := 0; i < n; i++ {
		if i > 0 {
			msgs = append(msgs, map[string]any{"role": "assistant", "content": "working"})
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": text})
	}
	return msgs
}

// bodyWithPrompts is a request body carrying the repeated history.
func bodyWithPrompts(n int, text string, tools string) []byte {
	raw, err := json.Marshal(repeatedPrompts(n, text))
	if err != nil {
		panic(err)
	}
	if tools == "" {
		return []byte(`{"messages":` + string(raw) + `}`)
	}
	return []byte(`{"messages":` + string(raw) + `,"tools":` + tools + `}`)
}

// claudeCodeToolList are the tool names Claude Code declares. A client that
// declares three or more of them is Claude Code.
const claudeCodeToolList = `[
	{"name":"TaskUpdate","description":"","input_schema":{}},
	{"name":"TaskCreate","description":"","input_schema":{}},
	{"name":"Bash","description":"","input_schema":{}}
]`

// Five identical prompts stop the request before it reaches an upstream.
func TestCheckPromptLoopClaude_FiveIdenticalPromptsStopTheRequest(t *testing.T) {
	h := armPromptLoopGuard(t)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(5, "fix the build", "")
	if !h.CheckPromptLoopClaude(rec, context.Background(), body, "claude-opus-5-5", false) {
		t.Fatal("expected the loop to be handled")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-9Router-Resilience"); got != "prompt-loop-intervention" {
		t.Errorf("resilience header = %q", got)
	}
	if !strings.Contains(rec.Body.String(), "PromptLoopDetected") {
		t.Errorf("body must name the fault, got %q", rec.Body.String())
	}
}

// A Claude Code client is told to compact, because that is the repair it
// knows: a repeated prompt there means the session's context broke.
func TestCheckPromptLoopClaude_ClaudeCodeGetsTheCompactInstruction(t *testing.T) {
	h := armPromptLoopGuard(t)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(5, "fix the build", claudeCodeToolList)
	if !h.CheckPromptLoopClaude(rec, context.Background(), body, "claude-opus-5-5", false) {
		t.Fatal("expected the loop to be handled")
	}
	if !strings.Contains(rec.Body.String(), "/compact") {
		t.Errorf("a Claude Code client must be told to compact, got %q", rec.Body.String())
	}
}

// A client that is not Claude Code gets the generic stop message, without a
// command it does not know.
func TestCheckPromptLoopOpenAI_PlainClientGetsTheGenericMessage(t *testing.T) {
	h := armPromptLoopGuard(t)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(5, "fix the build", "")
	if !h.CheckPromptLoopOpenAI(rec, context.Background(), body, "gpt-4o", false) {
		t.Fatal("expected the loop to be handled")
	}
	text := rec.Body.String()
	if strings.Contains(text, "/compact") {
		t.Errorf("a plain client must not be told to compact, got %q", text)
	}
	if !strings.Contains(text, "PromptLoopDetected") {
		t.Errorf("body must name the fault, got %q", text)
	}
	// The OpenAI shape has to stay parseable.
	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if choices, _ := resp["choices"].([]any); len(choices) == 0 {
		t.Error("expected at least one choice")
	}
}

// Four repetitions are still a plausible retry.
func TestCheckPromptLoop_FourPromptsAreNotALoop(t *testing.T) {
	h := armPromptLoopGuard(t)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(4, "fix the build", "")
	if h.CheckPromptLoopOpenAI(rec, context.Background(), body, "gpt-4o", false) {
		t.Fatal("expected four prompts to pass through")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("expected nothing written, got %q", rec.Body.String())
	}
}

// With the guard off, a repeated prompt is forwarded as usual.
func TestCheckPromptLoop_GuardOffLeavesTheRequestAlone(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(5, "fix the build", "")
	if h.CheckPromptLoopOpenAI(rec, context.Background(), body, "gpt-4o", false) {
		t.Fatal("expected the guard to stay out of the way")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("expected nothing written, got %q", rec.Body.String())
	}
}

// The streaming response has to stay valid SSE.
func TestCheckPromptLoopClaude_StreamStaysValidSSE(t *testing.T) {
	h := armPromptLoopGuard(t)
	rec := httptest.NewRecorder()
	body := bodyWithPrompts(5, "fix the build", "")
	if !h.CheckPromptLoopClaude(rec, context.Background(), body, "claude-opus-5-5", true) {
		t.Fatal("expected the loop to be handled")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type = %q", ct)
	}
	text := rec.Body.String()
	if !strings.Contains(text, "event: message_start") {
		t.Errorf("missing message_start, got %q", text)
	}
	if !strings.Contains(text, "event: message_stop") {
		t.Errorf("missing message_stop, got %q", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "" {
			continue
		}
		var evt map[string]any
		if err := json.Unmarshal([]byte(payload), &evt); err != nil {
			t.Errorf("SSE data is not JSON: %q", payload)
		}
	}
}
