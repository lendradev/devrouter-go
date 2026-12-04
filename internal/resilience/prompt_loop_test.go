package resilience

import (
	"strings"
	"testing"
)

// A prompt repeated five times in a row is a loop: the client lost track of
// what it sent and will send it again. The threshold is deliberately higher
// than the tool-loop one, because a prompt is what the human asked for.
func TestInspectPromptLoop_FiveIdenticalPromptsTrigger(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
	}
	intervention := InspectPromptLoop(messages, DefaultPromptLoopThreshold)
	if intervention == nil {
		t.Fatal("expected five identical prompts to be detected as a loop")
	}
	if intervention.CallCount != 5 {
		t.Errorf("prompt count = %d, want 5", intervention.CallCount)
	}
}

// Four is still a plausible retry, so it must not trip the guard.
func TestInspectPromptLoop_FourIdenticalPromptsDoNotTrigger(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
	}
	if intervention := InspectPromptLoop(messages, DefaultPromptLoopThreshold); intervention != nil {
		t.Fatalf("expected no intervention for four prompts, got %+v", intervention)
	}
}

// A different prompt in between breaks the run: the client did move on.
func TestInspectPromptLoop_DifferentPromptResetsTheCounter(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "now run the tests"},
		{"role": "assistant", "content": "running"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
	}
	if intervention := InspectPromptLoop(messages, DefaultPromptLoopThreshold); intervention != nil {
		t.Fatalf("expected the counter to reset on a different prompt, got %+v", intervention)
	}
}

// A tool result inside a user turn is the model talking to itself. It must
// not count as a prompt and must not reset the counter.
func TestInspectPromptLoop_ToolResultTurnNeitherCountsNorResets(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "output"},
		}},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
		{"role": "assistant", "content": "on it"},
		{"role": "user", "content": "fix the build"},
	}
	intervention := InspectPromptLoop(messages, DefaultPromptLoopThreshold)
	if intervention == nil {
		t.Fatal("expected the tool_result turn to leave the prompt count alone")
	}
	if intervention.CallCount != 5 {
		t.Errorf("prompt count = %d, want 5", intervention.CallCount)
	}
}

// A re-send that differs only in trailing whitespace is the same prompt.
func TestInspectPromptLoop_TrailingWhitespaceIsTheSamePrompt(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "fix the build"},
		{"role": "user", "content": "fix the build\n"},
		{"role": "user", "content": "fix the build  \n"},
		{"role": "user", "content": "fix the build"},
		{"role": "user", "content": "fix the build"},
	}
	intervention := InspectPromptLoop(messages, DefaultPromptLoopThreshold)
	if intervention == nil {
		t.Fatal("expected trailing whitespace to be ignored")
	}
}

// The intervention text must be truthful: the gateway answered the turn, so
// the client is told the model never saw it.
func TestPromptLoopIntervention_TextIsTruthful(t *testing.T) {
	intervention := &PromptLoopIntervention{CallCount: 5}
	text := intervention.FormatAssistantIntervention()
	if text == "" {
		t.Fatal("expected an intervention text")
	}
	if !strings.Contains(text, "did not forward") {
		t.Errorf("the text must say the turn was not forwarded, got %q", text)
	}
}

// The Responses wire format keeps the user turns in "input", so it gets its
// own reader.
func TestInspectPromptLoopResponses(t *testing.T) {
	items := []any{
		map[string]any{"role": "user", "content": "fix the build"},
		map[string]any{"role": "assistant", "content": "on it"},
		map[string]any{"role": "user", "content": "fix the build"},
		map[string]any{"role": "assistant", "content": "on it"},
		map[string]any{"role": "user", "content": "fix the build"},
		map[string]any{"role": "assistant", "content": "on it"},
		map[string]any{"role": "user", "content": "fix the build"},
		map[string]any{"role": "assistant", "content": "on it"},
		map[string]any{"role": "user", "content": "fix the build"},
	}
	intervention := InspectPromptLoopResponses(items, DefaultPromptLoopThreshold)
	if intervention == nil {
		t.Fatal("expected the Responses history to be scanned too")
	}
	if intervention.CallCount != 5 {
		t.Errorf("prompt count = %d, want 5", intervention.CallCount)
	}
}
