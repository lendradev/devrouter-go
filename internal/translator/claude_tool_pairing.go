package translator

import (
	"reflect"
	"sort"
	"strings"

	json "encoding/json/v2"
)

// Anthropic-compatible upstreams validate the tool_use/tool_result pairing of
// a request history, and they do not agree on how strict they are:
//
//   - Anthropic: every tool_use needs a tool_result in the very next user
//     message, and a tool_result whose call is missing is an "unexpected
//     tool_use_id" error.
//   - MiniMax (mcode/mavis): error code 2013, "invalid params, tool call and
//     result not match" for a call without a result, "tool result's tool id
//     (<id>) not found" for a result without a call, and "tool call result does
//     not follow tool call" for a result that is not adjacent to its call.
//
// The pairing rules are not cosmetic: one broken pair fails the whole request,
// so the conversation stays broken for every later turn of that session.
//
// This file holds the repair for the Claude-shaped history that goes to a
// Claude-speaking upstream. A call that was never answered is dropped rather
// than answered with a placeholder result: MiniMax rejects a result whose id
// does not correspond to an unresolved call in the current payload, so a
// synthetic result breaks it the very way an orphan result does.
//
// The OpenAI spelling of the same history (assistant tool_calls plus role:"tool"
// messages) is repaired by the chat handler's repairToolPairing, which runs
// after the history was trimmed.

// claudeCallTurn is one assistant turn that made tool calls.
type claudeCallTurn struct {
	// msgIndex is the index of the assistant turn in the message list.
	msgIndex int
	// ids are the ids the turn called, in the order the calls were made.
	ids []string
}

// claudeContentBlocks returns a message's content as a block array, and
// reports whether it could be made into one.
//
// A tool_result is a content block, so the message that answers a call has to
// carry a block array. A message whose content is a plain string can be
// reshaped into one — the string becomes a text block — so it can answer a
// call. A message whose content is missing, or is neither a string nor a
// block, cannot.
func claudeContentBlocks(msg map[string]any) ([]any, bool) {
	switch c := msg["content"].(type) {
	case []any:
		return c, true
	case string:
		// An empty string is not a text block: the emptiness rule treats it
		// as no content at all, so the message answers with the result alone.
		if strings.TrimSpace(c) == "" {
			return []any{}, true
		}
		return []any{map[string]any{"type": "text", "text": c}}, true
	case map[string]any:
		return []any{c}, true
	}
	return nil, false
}

// claudeToolCallIDs returns the ids the tool_use blocks of one message call.
func claudeToolCallIDs(msg map[string]any) []string {
	blocks, ok := msg["content"].([]any)
	if !ok {
		return nil
	}
	var ids []string
	for _, bRaw := range blocks {
		block, ok := bRaw.(map[string]any)
		if !ok {
			continue
		}
		bType, _ := block["type"].(string)
		if bType != "tool_use" && bType != "server_tool_use" {
			continue
		}
		if id, _ := block["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// isClaudeToolResultBlock reports whether a content block is a tool result.
func isClaudeToolResultBlock(block map[string]any) bool {
	bType, _ := block["type"].(string)
	return bType == "tool_result" || bType == "web_search_tool_result"
}

// claudeResultBlock returns the tool_result block of a message that names the
// given call id.
func claudeResultBlock(msg any, id string) map[string]any {
	m, ok := msg.(map[string]any)
	if !ok {
		return nil
	}
	blocks, ok := m["content"].([]any)
	if !ok {
		return nil
	}
	for _, bRaw := range blocks {
		block, ok := bRaw.(map[string]any)
		if !ok || !isClaudeToolResultBlock(block) {
			continue
		}
		if bid, _ := block["tool_use_id"].(string); bid == id {
			return block
		}
	}
	return nil
}

// claudeResultLoc is where a tool_result block sits in the history.
type claudeResultLoc struct {
	msgIndex   int
	blockIndex int
}

// RepairClaudeToolPairing makes a Claude-shaped conversation's tool calls and
// tool results pair up the way an Anthropic-compatible upstream requires, and
// reports whether anything changed.
//
// The rules, applied over the history:
//
//  1. A tool_result whose call is nowhere in the conversation is dropped. Its
//     call was trimmed away, or it never existed — either way the upstream
//     refuses the whole request ("tool result's tool id (...) not found",
//     MiniMax 2013).
//
//  2. A second result for a call that already has one is dropped: Anthropic
//     answers "each tool_use must have a single result".
//
//  3. A result has to sit in the user message immediately after the turn that
//     made the call. "tool call result does not follow tool call" (MiniMax
//     2013) is that rule, so a result found further down the history is moved
//     forward into that message. The results of one turn lead the message, in
//     the order the calls were made: Anthropic reads a tool_result that is not
//     first in the content array as a request it refuses.
//
//  4. A tool_use whose result never arrived is dropped — unless it is the
//     last turn of the conversation, which is a prefill the client asked for
//     and must survive untouched. This is the half Anthropic names "tool_use
//     ids were found without tool_result blocks immediately after" and MiniMax
//     names "tool call and result not match". The call is dropped rather than
//     answered with a placeholder result because MiniMax rejects a result
//     whose id is not an unresolved call in the payload — a synthetic result
//     is refused exactly like an orphan.
//
// A tool_result block that shares a message with other blocks keeps them: only
// the unpairable block is dropped, and the message survives when something
// else remains. A message left with no content is dropped by the caller's own
// emptiness rule.
func RepairClaudeToolPairing(messages []any) ([]any, bool) {
	if len(messages) == 0 {
		return messages, false
	}

	// The calls of every assistant turn, in the order they were made, and the
	// turn that owns each call id.
	var turns []claudeCallTurn
	owner := map[string]int{}
	for i, mRaw := range messages {
		msg, ok := mRaw.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role != "assistant" {
			continue
		}
		ids := claudeToolCallIDs(msg)
		if len(ids) == 0 {
			continue
		}
		ownerIdx := len(turns)
		turns = append(turns, claudeCallTurn{msgIndex: i, ids: ids})
		for _, id := range ids {
			if _, taken := owner[id]; !taken {
				owner[id] = ownerIdx
			}
		}
	}

	// The result that answers each call, and where it sits. A second result
	// for a call that already has one is a duplicate and is dropped.
	results := map[string]claudeResultLoc{}
	duplicate := map[int]map[int]bool{}
	for i, mRaw := range messages {
		msg, ok := mRaw.(map[string]any)
		if !ok {
			continue
		}
		blocks, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		for bi, bRaw := range blocks {
			block, ok := bRaw.(map[string]any)
			if !ok || !isClaudeToolResultBlock(block) {
				continue
			}
			id, _ := block["tool_use_id"].(string)
			if id == "" {
				continue
			}
			if _, seen := results[id]; seen {
				if duplicate[i] == nil {
					duplicate[i] = map[int]bool{}
				}
				duplicate[i][bi] = true
				continue
			}
			results[id] = claudeResultLoc{msgIndex: i, blockIndex: bi}
		}
	}

	// The results that lead the message their call was answered in, keyed by
	// that message.
	movedInto := map[int][]any{}
	// The calls that stay (answered) and the calls that are dropped
	// (unanswered).
	answered := map[string]bool{}
	unanswered := map[string]bool{}

	for _, turn := range turns {
		target := turn.msgIndex + 1
		targetUsable := false
		if target < len(messages) {
			if next, ok := messages[target].(map[string]any); ok {
				if role, _ := next["role"].(string); role == "user" {
					// The target has to be able to carry the result. A user
					// turn whose content is a plain string can: the string
					// becomes a text block and the result leads it. A target
					// that cannot hold blocks cannot answer the call at all,
					// so the call is treated as unanswered rather than left
					// pointing at a result that will be dropped.
					if _, canHold := claudeContentBlocks(next); canHold {
						targetUsable = true
					}
				}
			}
		}
		for _, id := range turn.ids {
			loc, hasResult := results[id]
			if !hasResult || !targetUsable {
				// A call that was never answered. The last turn of the
				// conversation is a prefill the client asked for, so its
				// call survives; an earlier one is a broken pair and the
				// upstream refuses the whole request over it.
				if turn.msgIndex < len(messages)-1 {
					unanswered[id] = true
				}
				continue
			}
			answered[id] = true
			block := claudeResultBlock(messages[loc.msgIndex], id)
			if block == nil {
				unanswered[id] = true
				delete(answered, id)
				continue
			}
			movedInto[target] = append(movedInto[target], block)
		}
	}

	// The results of one turn lead the message they move into, in the order
	// the calls were made.
	for target, moved := range movedInto {
		movedInto[target] = orderResultsByCallOrder(moved, turns, target)
	}

	changed := false
	out := make([]any, 0, len(messages))
	for i, mRaw := range messages {
		msg, ok := mRaw.(map[string]any)
		if !ok {
			out = append(out, mRaw)
			continue
		}
		blocks, isBlockArray := msg["content"].([]any)
		moved := movedInto[i]
		if !isBlockArray && len(moved) == 0 {
			out = append(out, mRaw)
			continue
		}
		if !isBlockArray {
			// The message answers a call, so it has to carry blocks. A plain
			// string content becomes a text block: without this the result
			// would be deleted from where it was and never inserted here,
			// leaving the call with no result at all — the exact shape the
			// upstream refuses with code 2013, and one that makes the repair
			// report a change on every turn of the session.
			reshaped, canHold := claudeContentBlocks(msg)
			if !canHold {
				out = append(out, mRaw)
				continue
			}
			blocks = reshaped
		}

		kept := make([]any, 0, len(blocks))
		for bi, bRaw := range blocks {
			block, ok := bRaw.(map[string]any)
			if !ok {
				kept = append(kept, bRaw)
				continue
			}
			if duplicate[i] != nil && duplicate[i][bi] {
				// A second result for a call that already has one.
				continue
			}
			bType, _ := block["type"].(string)
			switch {
			case isClaudeToolResultBlock(block):
				id, _ := block["tool_use_id"].(string)
				if id == "" {
					// A result without a call cannot be answered.
					continue
				}
				if _, owned := owner[id]; !owned {
					// A result whose call is not in the conversation.
					continue
				}
				if !answered[id] {
					// A result whose call was dropped as unanswered.
					continue
				}
				// An answered result is re-added at the front of the message
				// its call was answered in, so it is not kept here.
			case bType == "tool_use" || bType == "server_tool_use":
				id, _ := block["id"].(string)
				if id != "" && unanswered[id] {
					continue
				}
				kept = append(kept, bRaw)
			default:
				kept = append(kept, bRaw)
			}
		}

		// The results moved in from further down the history lead the message:
		// Anthropic reads a tool_result that is not first in the content array
		// as a request it refuses.
		if moved := movedInto[i]; len(moved) > 0 {
			kept = append(moved, kept...)
		}

		if !reflect.DeepEqual(kept, blocks) {
			msg["content"] = kept
			changed = true
		}
		out = append(out, msg)
	}
	return out, changed
}

// orderResultsByCallOrder sorts the result blocks of one message by the order
// the calls were made, so the result of the first call comes first.
func orderResultsByCallOrder(results []any, turns []claudeCallTurn, target int) []any {
	order := map[string]int{}
	for _, turn := range turns {
		if turn.msgIndex+1 != target {
			continue
		}
		for i, id := range turn.ids {
			if _, taken := order[id]; !taken {
				order[id] = i
			}
		}
	}
	out := make([]any, len(results))
	copy(out, results)
	sort.SliceStable(out, func(a, b int) bool {
		return claudeResultRank(out[a], order) < claudeResultRank(out[b], order)
	})
	return out
}

// claudeResultRank returns the position of a result block in the call order,
// or a high number when the call is not in that order.
func claudeResultRank(block any, order map[string]int) int {
	m, ok := block.(map[string]any)
	if !ok {
		return 1 << 30
	}
	id, _ := m["tool_use_id"].(string)
	if rank, ok := order[id]; ok {
		return rank
	}
	return 1 << 30
}

// RepairClaudeToolPairingBody applies RepairClaudeToolPairing to the messages
// of an encoded Claude Messages body. The caller's own bytes are returned when
// nothing was broken, so the common case pays a walk and no re-encode.
func RepairClaudeToolPairingBody(body []byte) []byte {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body
	}
	messages, ok := req["messages"].([]any)
	if !ok || len(messages) == 0 {
		return body
	}
	repaired, changed := RepairClaudeToolPairing(messages)
	if !changed {
		return body
	}
	req["messages"] = repaired
	out, err := json.Marshal(req)
	if err != nil {
		return body
	}
	return out
}
