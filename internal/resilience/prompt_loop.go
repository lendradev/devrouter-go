package resilience

import (
	"fmt"
	"strings"
	"unicode"
)

// DefaultPromptLoopThreshold is the number of consecutive identical user
// prompts that make a turn a loop. It is deliberately higher than
// DefaultStalledToolLoopThreshold: a repeated tool call is a machine spinning
// on one call, while a repeated prompt may be a client retrying on purpose —
// so the bar for stopping the turn is higher.
const DefaultPromptLoopThreshold = 5

// PromptLoopIntervention describes a repeated-prompt loop found in a request
// history.
type PromptLoopIntervention struct {
	// CallCount is how many consecutive identical prompts the history ends with.
	CallCount int `json:"call_count"`
	// Message is the internal one-line reason.
	Message string `json:"message"`
	// Intervention is the text the client is answered with.
	Intervention string `json:"intervention"`
}

// FormatAssistantIntervention returns the text a client that is not Claude
// Code receives. The wording must stay truthful: the gateway answered the
// turn itself, so the client is told the turn never reached the model.
func (i *PromptLoopIntervention) FormatAssistantIntervention() string {
	return fmt.Sprintf(
		"System Intervention [PromptLoopDetected]: you are in a loop. The same prompt was sent %d times in a row with no new instruction in between. The gateway answered this turn itself and did not forward it to the model, so sending the same prompt again will not change anything. Stop and send a new prompt.",
		i.CallCount,
	)
}

// InspectPromptLoop scans a Chat Completions / Anthropic Messages history for
// threshold consecutive identical user prompts.
//
// Only human turns count. A user message carrying nothing but tool_result
// blocks is a tool turn in Claude's wire format, not a prompt: it is skipped
// entirely, so it neither counts towards the loop nor resets the counter.
//
// A different prompt resets the counter, so two identical prompts, then
// another prompt, then two more identical ones is not a loop.
func InspectPromptLoop(messages []map[string]any, threshold int) *PromptLoopIntervention {
	if threshold <= 0 {
		threshold = DefaultPromptLoopThreshold
	}

	var prompts []string
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role != "user" {
			continue
		}
		if text, ok := userPromptTurn(msg); ok {
			prompts = append(prompts, text)
		}
	}
	return promptLoopIntervention(prompts, threshold)
}

// InspectPromptLoopResponses scans a Responses `input` array for threshold
// consecutive identical user prompts. The Responses wire format keeps the user
// turns in `input` instead of `messages`, so it gets its own reader.
func InspectPromptLoopResponses(items []any, threshold int) *PromptLoopIntervention {
	if threshold <= 0 {
		threshold = DefaultPromptLoopThreshold
	}

	var prompts []string
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := item["role"].(string)
		if role != "user" {
			continue
		}
		if text, ok := responsesPromptTurn(item); ok {
			prompts = append(prompts, text)
		}
	}
	return promptLoopIntervention(prompts, threshold)
}

// promptLoopIntervention reports a loop when the history ends with threshold
// consecutive identical prompts.
//
// The scan runs from the end of the history, so only a repetition the current
// turn belongs to counts: five identical prompts earlier in the history,
// followed by other turns, is not a loop the client is in right now.
func promptLoopIntervention(prompts []string, threshold int) *PromptLoopIntervention {
	if len(prompts) < threshold {
		return nil
	}
	last := prompts[len(prompts)-1]

	consecutive := 1
	for i := len(prompts) - 2; i >= 0; i-- {
		if prompts[i] != last {
			break
		}
		consecutive++
	}
	if consecutive < threshold {
		return nil
	}

	intervention := &PromptLoopIntervention{
		CallCount: consecutive,
		Message:   fmt.Sprintf("prompt loop detected: the same prompt was sent %d times in a row", consecutive),
	}
	intervention.Intervention = intervention.FormatAssistantIntervention()
	return intervention
}

// userPromptTurn reads the human text of one Chat/Anthropic user message. The
// bool is false when the message carries no human text at all — a tool turn,
// or an empty message — and must therefore be ignored by the loop counter.
func userPromptTurn(msg map[string]any) (string, bool) {
	switch content := msg["content"].(type) {
	case string:
		text := normalizePrompt(content)
		if text == "" {
			return "", false
		}
		return text, true
	case []any:
		var b strings.Builder
		for _, raw := range content {
			block, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := block["type"].(string)
			if typ != "text" && typ != "input_text" {
				continue
			}
			txt, _ := block["text"].(string)
			b.WriteString(txt)
		}
		text := normalizePrompt(b.String())
		if text == "" {
			return "", false
		}
		return text, true
	default:
		return "", false
	}
}

// responsesPromptTurn reads the human text of one Responses input item.
func responsesPromptTurn(item map[string]any) (string, bool) {
	switch content := item["content"].(type) {
	case string:
		text := normalizePrompt(content)
		if text == "" {
			return "", false
		}
		return text, true
	case []any:
		var b strings.Builder
		for _, raw := range content {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := part["type"].(string)
			if typ != "input_text" && typ != "text" {
				continue
			}
			txt, _ := part["text"].(string)
			b.WriteString(txt)
		}
		text := normalizePrompt(b.String())
		if text == "" {
			return "", false
		}
		return text, true
	default:
		return "", false
	}
}

// normalizePrompt drops the trailing whitespace, so a re-send that differs
// only in whitespace still counts as the same prompt. Leading whitespace is
// kept: it is part of the text the client wrote.
func normalizePrompt(s string) string {
	return strings.TrimRightFunc(s, unicode.IsSpace)
}
