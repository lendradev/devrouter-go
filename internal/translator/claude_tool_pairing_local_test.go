package translator

import (
	"encoding/json"
	"testing"
)

// The Anthropic Messages API reads a tool_use and its tool_result as a pair.
// A history whose pairs are broken is refused whole, and the refusal sticks
// for every later turn of that session.
//
// The rules the upstream enforces, and the cases below:
//
//   - a tool_result whose call is nowhere in the conversation is an orphan
//   - a second result for a call that already has one is a duplicate
//   - a result must sit in the user message right after the call, and lead
//     that message's content array
//   - a tool_use that was never answered fails the request, unless it is the
//     last turn (a prefill the client asked for)
func pairingMessages(t *testing.T, body []byte) []any {
	t.Helper()
	var req struct {
		Messages []any `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	return req.Messages
}

func pairingBlock(t *testing.T, msg any, index int) map[string]any {
	t.Helper()
	m, ok := msg.(map[string]any)
	if !ok {
		t.Fatalf("message %d is not an object: %v", index, msg)
	}
	blocks, ok := m["content"].([]any)
	if !ok {
		t.Fatalf("message %d content is not an array: %v", index, m["content"])
	}
	if index >= len(blocks) {
		t.Fatalf("message %d has %d blocks, wanted index %d", index, len(blocks), index)
	}
	block, ok := blocks[index].(map[string]any)
	if !ok {
		t.Fatalf("block %d of message %d is not an object: %v", index, index, blocks[index])
	}
	return block
}

func TestRepairClaudeToolPairing_DropsOrphanResult(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "AGENTS.md"},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_99Z", "content": "stale"},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("an orphan tool_result must be reported as a change")
	}
	// The orphan's message is left with nothing, so the message itself goes
	// too. What matters is that no result for an unknown call survives.
	for i, msg := range out {
		m, _ := msg.(map[string]any)
		blocks, _ := m["content"].([]any)
		for _, bRaw := range blocks {
			block, _ := bRaw.(map[string]any)
			if block["type"] == "tool_result" && block["tool_use_id"] == "toolu_99Z" {
				t.Fatalf("the orphan result must be gone, found it in message %d", i)
			}
		}
	}
}

func TestRepairClaudeToolPairing_DropsDuplicateResult(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "first"},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "second"},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("a duplicate tool_result must be reported as a change")
	}
	kept := 0
	for _, msg := range out {
		m, _ := msg.(map[string]any)
		blocks, _ := m["content"].([]any)
		for _, bRaw := range blocks {
			block, _ := bRaw.(map[string]any)
			if block["type"] == "tool_result" {
				kept++
			}
		}
	}
	if kept != 1 {
		t.Fatalf("exactly one result must survive, got %d", kept)
	}
}

func TestRepairClaudeToolPairing_ResultLeadsItsMessage(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "here is the result"},
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "AGENTS.md"},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("a tool_result that does not lead its message must be reported as a change")
	}
	first := pairingBlock(t, out[2], 0)
	if first["type"] != "tool_result" {
		t.Fatalf("the tool_result must come first, got %v", first["type"])
	}
}

func TestRepairClaudeToolPairing_DropsUnansweredCall(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": "and now something else"},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if !changed {
		t.Fatal("an unanswered tool_use must be reported as a change")
	}
	m, _ := out[1].(map[string]any)
	blocks, _ := m["content"].([]any)
	if len(blocks) != 0 {
		t.Fatalf("the unanswered call must be gone, got %d blocks", len(blocks))
	}
}

func TestRepairClaudeToolPairing_KeepsUnansweredLastTurn(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
	}
	out, changed := RepairClaudeToolPairing(messages)
	if changed {
		t.Fatal("a prefill in the last turn must survive untouched")
	}
	m, _ := out[1].(map[string]any)
	blocks, _ := m["content"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("the prefill must survive, got %d blocks", len(blocks))
	}
}

func TestRepairClaudeToolPairing_LeavesHealthyHistoryAlone(t *testing.T) {
	messages := []any{
		map[string]any{"role": "user", "content": "run ls"},
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "toolu_01A", "name": "Bash", "input": map[string]any{"command": "ls"}},
		}},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "toolu_01A", "content": "AGENTS.md"},
		}},
	}
	_, changed := RepairClaudeToolPairing(messages)
	if changed {
		t.Fatal("a healthy history must not be reported as changed")
	}
}
