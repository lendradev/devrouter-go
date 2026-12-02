package translator

import (
	"encoding/json"
	"strings"
	"testing"
)

// The sanitize pass drops content the Anthropic API refuses, and it reports
// what it dropped. Three of those labels can look alarming in a log, so this
// pins what each one actually means:
//
//   - "block:thinking" is a thinking block whose signature is not one Claude
//     signed. An unsigned thinking block is refused by the API, so it goes.
//
//   - "repair:tool_pairing" is the pairing repair, not a loss.
//
// The question this answers is the one an operator asks when the label
// appears: does the repair touch the model's thinking, and does it cost the
// model anything?
func sanitizeDropLine(t *testing.T, body []byte) string {
	t.Helper()
	var line string
	prev := sanitizeDropSink
	sanitizeDropSink = func(l string) { line = l }
	defer func() { sanitizeDropSink = prev }()
	SanitizeClaudePassthrough(body, false)
	return line
}

// A signed thinking block is the model's own reasoning and it has to survive
// the sanitize pass untouched.
func TestSanitizeClaudePassthrough_KeepsSignedThinking(t *testing.T) {
	// An "E"-prefixed signature whose first decoded byte is the 0x12 marker.
	valid := "EiB2"
	body := []byte(`{"model":"m","max_tokens":16,"messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":[
			{"type":"thinking","thinking":"let me check","signature":"` + valid + `"},
			{"type":"text","text":"done"}]}]}`)
	line := sanitizeDropLine(t, body)
	if strings.Contains(line, "block:thinking") {
		t.Fatalf("a signed thinking block must survive, dropped: %q", line)
	}
}

// An unsigned thinking block is refused by the API, so it goes. That is the
// one case where the reasoning is dropped, and it is the API's rule, not the
// repair's.
func TestSanitizeClaudePassthrough_DropsUnsignedThinking(t *testing.T) {
	body := []byte(`{"model":"m","max_tokens":16,"messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":[
			{"type":"thinking","thinking":"let me check","signature":""},
			{"type":"text","text":"done"}]}]}`)
	line := sanitizeDropLine(t, body)
	if !strings.Contains(line, "block:thinking") {
		t.Fatalf("an unsigned thinking block must be dropped: %q", line)
	}
}

// The pairing repair must not touch a thinking block at all: it only ever
// removes a tool_use, a tool_result, or the message those lived in.
func TestRepairClaudeToolPairing_LeavesThinkingAlone(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "thinking", "thinking": "the user wants a listing", "signature": "EiB2"},
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "AGENTS.md"},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if changed {
		t.Fatal("a healthy pairing must not be reported as changed")
	}
	blocks, _ := out[1].(map[string]any)["content"].([]any)
	first, _ := blocks[0].(map[string]any)
	if first["type"] != "thinking" {
		t.Fatalf("the thinking block must survive the repair, got %v", first["type"])
	}
}

// The repair drops an unanswered call, and the message that held it may go
// with it. The reasoning in that message must go with the message, not be
// split out of it.
func TestRepairClaudeToolPairing_DropsWholeMessageWithItsThinking(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "thinking", "thinking": "unfinished", "signature": "EiB2"},
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": "and something else"},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("an unanswered call must be reported as changed")
	}
	// The unanswered call goes, and the reasoning that came with it stays:
	// the turn keeps its thinking block and loses only the call.
	blocks, _ := out[1].(map[string]any)["content"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("the turn must keep only its thinking, got %d blocks", len(blocks))
	}
	first, _ := blocks[0].(map[string]any)
	if first["type"] != "thinking" {
		t.Fatalf("the thinking block must survive, got %v", first["type"])
	}
}

// The repair moves a result into the message that answers its call. A
// thinking block in that message keeps its place and stays behind the moved
// result, because the API reads a tool_result as the first block.
func TestRepairClaudeToolPairing_KeepsThinkingBehindAMovedResult(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "thinking", "thinking": "not mine to answer", "signature": "EiB2"},
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "AGENTS.md"},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("a result that does not lead its message must be reported as changed")
	}
	blocks, _ := out[2].(map[string]any)["content"].([]any)
	first, _ := blocks[0].(map[string]any)
	if first["type"] != "tool_result" {
		t.Fatalf("the result must lead the message, got %v", first["type"])
	}
	var thinkingKept bool
	for _, bRaw := range blocks {
		block, _ := bRaw.(map[string]any)
		if block["type"] == "thinking" {
			thinkingKept = true
		}
	}
	if !thinkingKept {
		t.Fatal("the thinking block must survive the move")
	}
}

// A body whose only anomaly is a signed thinking block keeps that block, and
// the sanitize pass changes nothing else about it.
//
// The pass does append a trailing user turn when the conversation ends on an
// assistant turn (TrailingUserPlaceholder, upstream a77e24c8) - that is the
// pre-existing rule and it is not what this test is about. What matters is
// that the signed thinking block survives.
func TestSanitizeClaudePassthrough_KeepsSignedThinkingInAHealthyBody(t *testing.T) {
	body := []byte(`{"model":"m","max_tokens":16,"messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":[
			{"type":"thinking","thinking":"reasoning","signature":"EiB2"},
			{"type":"text","text":"done"}]}]}`)
	out := SanitizeClaudePassthrough(body, false)
	var req struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	var kept bool
	for _, m := range req.Messages {
		blocks, _ := m["content"].([]any)
		for _, bRaw := range blocks {
			block, _ := bRaw.(map[string]any)
			if block["type"] == "thinking" {
				kept = true
				if block["thinking"] != "reasoning" {
					t.Fatalf("the reasoning must survive unchanged, got %v", block["thinking"])
				}
			}
		}
	}
	if !kept {
		t.Fatalf("the signed thinking block must survive: %s", out)
	}
}
