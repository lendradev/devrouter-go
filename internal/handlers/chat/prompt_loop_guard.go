package chat

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"9router/proxy/internal/constants"
	json "9router/proxy/internal/fastjson"
	"9router/proxy/internal/log"
	"9router/proxy/internal/resilience"
	"9router/proxy/internal/translator"
)

// Prompt-loop guard — a client that sends the SAME prompt five times in a row
// is in a loop that will not terminate on its own, so the gateway answers the
// fifth turn itself instead of forwarding it.
//
// This is a separate mechanism from the stalled-tool-loop check: that one
// watches identical TOOL CALLS at threshold 3 and is deliberately disabled
// (the turn is left to the model). This one watches identical PROMPTS at
// threshold 5 and does terminate the turn.

// promptLoopInterventionHeader marks a turn the gateway answered itself. It
// reuses the tool-loop header family so a client can tell "the gateway
// stepped in" from "the model answered".
const promptLoopInterventionHeader = "X-9Router-Resilience"

// promptLoopInterventionValue is the header value of a prompt-loop turn.
const promptLoopInterventionValue = "prompt-loop-intervention"

// claudeCodeCompactInstruction is what a Claude Code client receives. A
// repeated-prompt loop in Claude Code means the conversation context is
// corrupted, and /compact is the command that repairs it, so the instruction
// names the command and tells the agent to run it and try again.
//
// The wording is imperative and names the command in backticks so the agent
// acts on it rather than reading it as commentary about the loop.
const claudeCodeCompactInstruction = "System Intervention [PromptLoopDetected]: you are in a loop. The same prompt was sent 5 times in a row with no new instruction in between, which means the conversation context is corrupted. Run `/compact` now, then send the prompt again. The gateway answered this turn itself and did not forward it to the model, so repeating the prompt without compacting will not change anything."

// promptLoopTool is one entry of a request's declared tools. The Claude
// Messages format carries the name flat; the OpenAI Chat format nests it
// under "function".
type promptLoopTool struct {
	Name     string `json:"name"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}

// promptLoopRequestBody is the slice of a request body the guard reads. It is
// decoded only when the operator armed the guard, so the default cost of a
// request stays what it was.
type promptLoopRequestBody struct {
	Messages []map[string]any `json:"messages"`
	Tools    []promptLoopTool  `json:"tools"`
}

// CheckPromptLoopOpenAI inspects an OpenAI Chat Completions history for a
// repeated-prompt loop and, when it finds one, writes the intervention
// response and returns true so the caller stops before any upstream call.
//
// It returns false without writing anything when there is no loop or when the
// operator turned the guard off.
func (h *ChatHandler) CheckPromptLoopOpenAI(w http.ResponseWriter, ctx context.Context, body []byte, model string, isStream bool) bool {
	if !h.promptLoopEnabled(ctx) {
		return false
	}
	var req promptLoopRequestBody
	if err := json.Unmarshal(body, &req); err != nil {
		return false
	}
	intervention := resilience.InspectPromptLoop(req.Messages, resilience.DefaultPromptLoopThreshold)
	if intervention == nil {
		return false
	}
	// A Claude Code client is answered with the /compact instruction instead:
	// the loop means its context is corrupted, and only the client can repair
	// that by compacting.
	if declaresClaudeCodeTools(req.toolNames()) {
		writePromptLoopOpenAI(w, claudeCodeCompactInstruction, model, isStream)
		log.Warn("resilience", "prompt loop detected (claude code)", "count", intervention.CallCount, "model", model)
		return true
	}
	writePromptLoopOpenAI(w, intervention.FormatAssistantIntervention(), model, isStream)
	log.Warn("resilience", "prompt loop detected", "count", intervention.CallCount, "model", model)
	return true
}

// CheckPromptLoopClaude inspects an Anthropic Messages history for a
// repeated-prompt loop and, when it finds one, writes the intervention
// response and returns true so the caller stops before any upstream call.
func (h *ChatHandler) CheckPromptLoopClaude(w http.ResponseWriter, ctx context.Context, body []byte, model string, isStream bool) bool {
	if !h.promptLoopEnabled(ctx) {
		return false
	}
	var req promptLoopRequestBody
	if err := json.Unmarshal(body, &req); err != nil {
		return false
	}
	intervention := resilience.InspectPromptLoop(req.Messages, resilience.DefaultPromptLoopThreshold)
	if intervention == nil {
		return false
	}
	if declaresClaudeCodeTools(req.toolNames()) {
		writePromptLoopClaude(w, claudeCodeCompactInstruction, model, isStream)
		log.Warn("resilience", "prompt loop detected (claude code)", "count", intervention.CallCount, "model", model)
		return true
	}
	writePromptLoopClaude(w, intervention.FormatAssistantIntervention(), model, isStream)
	log.Warn("resilience", "prompt loop detected", "count", intervention.CallCount, "model", model)
	return true
}

// CheckPromptLoopResponses inspects a Responses request for a repeated-prompt
// loop and, when it finds one, writes the intervention response and returns
// true so the caller stops before any upstream call.
//
// The Responses wire format keeps the user turns in "input" instead of
// "messages", so the history is read from there.
func (h *ChatHandler) CheckPromptLoopResponses(w http.ResponseWriter, ctx context.Context, body []byte, model string, isStream bool) bool {
	if !h.promptLoopEnabled(ctx) {
		return false
	}
	var req struct {
		Input  []map[string]any `json:"input"`
		Tools  []promptLoopTool `json:"tools"`
		Stream bool             `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return false
	}
	items := make([]any, 0, len(req.Input))
	for _, item := range req.Input {
		items = append(items, item)
	}
	intervention := resilience.InspectPromptLoopResponses(items, resilience.DefaultPromptLoopThreshold)
	if intervention == nil {
		return false
	}
	if declaresClaudeCodeTools(promptLoopToolNames(req.Tools)) {
		writePromptLoopResponses(w, claudeCodeCompactInstruction, model, isStream)
		log.Warn("resilience", "prompt loop detected (claude code)", "count", intervention.CallCount, "model", model)
		return true
	}
	writePromptLoopResponses(w, intervention.FormatAssistantIntervention(), model, isStream)
	log.Warn("resilience", "prompt loop detected", "count", intervention.CallCount, "model", model)
	return true
}

// promptLoopEnabled reports whether the operator left the guard armed.
//
// The guard is off by default: a false positive on a legitimate client stops
// a turn that would have worked, and only the operator can judge that risk
// for their own traffic.
func (h *ChatHandler) promptLoopEnabled(ctx context.Context) bool {
	if h == nil || h.Repo == nil {
		return false
	}
	settings := h.settingsForRequest(ctx)
	if settings == nil {
		return false
	}
	return settings.PromptLoopGuardEnabled
}

// toolNames collects the declared tool names of a request.
func (b promptLoopRequestBody) toolNames() map[string]bool {
	return promptLoopToolNames(b.Tools)
}

// promptLoopToolNames collects the declared tool names from either wire
// shape: flat (Claude Messages) or nested under "function" (OpenAI Chat).
func promptLoopToolNames(tools []promptLoopTool) map[string]bool {
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if tool.Name != "" {
			names[tool.Name] = true
		}
		if tool.Function.Name != "" {
			names[tool.Function.Name] = true
		}
	}
	return names
}

// writePromptLoopOpenAI writes the intervention response to an OpenAI Chat
// Completions client (streaming or non-streaming).
func writePromptLoopOpenAI(w http.ResponseWriter, msg, model string, isStream bool) {
	id := fmt.Sprintf("chatcmpl-prompt-loop-%d", time.Now().Unix())
	created := time.Now().Unix()

	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		firstChunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role":    "assistant",
						"content": msg,
					},
					"finish_reason": nil,
				},
			},
		}
		fc, _ := json.Marshal(firstChunk)
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(fc)
		_, _ = w.Write([]byte("\n\n"))
		if flusher != nil {
			flusher.Flush()
		}

		finalChunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         map[string]any{},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     1,
				"completion_tokens": 1,
				"total_tokens":      2,
			},
		}
		final, _ := json.Marshal(finalChunk)
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(final)
		_, _ = w.Write([]byte("\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		return
	}

	resp := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{
			{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": msg,
				},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     1,
			"completion_tokens": 1,
			"total_tokens":      2,
		},
	}
	respBytes, _ := json.Marshal(resp)
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBytes)
}

// writePromptLoopClaude writes the intervention response to an Anthropic
// Messages client (streaming or non-streaming).
func writePromptLoopClaude(w http.ResponseWriter, msg, model string, isStream bool) {
	id := fmt.Sprintf("msg_prompt_loop_%d", time.Now().Unix())

	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		startEvt := map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":            id,
				"type":          "message",
				"role":          "assistant",
				"model":         model,
				"content":       []any{},
				"stop_reason":   nil,
				"stop_sequence": nil,
				"usage": map[string]any{
					"input_tokens":  1,
					"output_tokens": 1,
				},
			},
		}
		sb, _ := json.Marshal(startEvt)
		_, _ = w.Write([]byte("event: message_start\ndata: "))
		_, _ = w.Write(sb)
		_, _ = w.Write([]byte("\n\n"))

		cStart := map[string]any{
			"type":  "content_block_start",
			"index": 0,
			"content_block": map[string]any{
				"type": "text",
				"text": "",
			},
		}
		csb, _ := json.Marshal(cStart)
		_, _ = w.Write([]byte("event: content_block_start\ndata: "))
		_, _ = w.Write(csb)
		_, _ = w.Write([]byte("\n\n"))

		cDelta := map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{
				"type": "text_delta",
				"text": msg,
			},
		}
		cdb, _ := json.Marshal(cDelta)
		_, _ = w.Write([]byte("event: content_block_delta\ndata: "))
		_, _ = w.Write(cdb)
		_, _ = w.Write([]byte("\n\n"))

		cStop := map[string]any{
			"type":  "content_block_stop",
			"index": 0,
		}
		csStop, _ := json.Marshal(cStop)
		_, _ = w.Write([]byte("event: content_block_stop\ndata: "))
		_, _ = w.Write(csStop)
		_, _ = w.Write([]byte("\n\n"))

		mDelta := map[string]any{
			"type": "message_delta",
			"delta": map[string]any{
				"stop_reason":   "end_turn",
				"stop_sequence": nil,
			},
			"usage": map[string]any{
				"output_tokens": 1,
			},
		}
		mdb, _ := json.Marshal(mDelta)
		_, _ = w.Write([]byte("event: message_delta\ndata: "))
		_, _ = w.Write(mdb)
		_, _ = w.Write([]byte("\n\n"))

		_, _ = w.Write([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		return
	}

	resp := map[string]any{
		"id":          id,
		"type":        "message",
		"role":        "assistant",
		"model":       model,
		"content":     []map[string]any{{"type": "text", "text": msg}},
		"stop_reason": "end_turn",
		"usage": map[string]any{
			"input_tokens":  1,
			"output_tokens": 1,
		},
	}
	respBytes, _ := json.Marshal(resp)
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBytes)
}

// writePromptLoopResponses writes the intervention response to an OpenAI
// Responses client (streaming or non-streaming).
//
// The Responses shape is produced by the gateway's own translator rather than
// hand-written here, so the event set, the item ids and the terminal
// response.completed are the same ones a real Responses turn carries.
func writePromptLoopResponses(w http.ResponseWriter, msg, model string, isStream bool) {
	chunkID := fmt.Sprintf("prompt_loop_%d", time.Now().Unix())
	finish := "stop"

	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		state := translator.InitResponsesState(model, true)
		events := translator.TranslateOpenAIToResponses(&translator.OpenAIChunk{
			ID:    chunkID,
			Model: model,
			Choices: []translator.OpenAIChoice{{
				Index: 0,
				Delta: translator.OpenAIDelta{
					Role:    "assistant",
					Content: msg,
				},
				FinishReason: &finish,
			}},
			Usage: &translator.OpenAIUsage{
				PromptTokens:     1,
				CompletionTokens: 1,
			},
		}, state)
		for _, ev := range events {
			_, _ = w.Write([]byte(translator.FormatResponsesSSE(ev)))
		}
		if flusher != nil {
			flusher.Flush()
		}
		return
	}

	chatBody, _ := json.Marshal(map[string]any{
		"id":    chunkID,
		"model": model,
		"choices": []any{
			map[string]any{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": msg,
				},
				"finish_reason": finish,
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     1,
			"completion_tokens": 1,
			"total_tokens":      2,
		},
	})
	converted, err := translator.ChatResponseToResponses(chatBody)
	if err != nil {
		// The translation is the same code path a real Responses turn takes,
		// so a failure here is a bug rather than a client problem. Fall back to
		// the raw body so the client still gets an answer.
		converted = chatBody
	}
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.Header().Set(promptLoopInterventionHeader, promptLoopInterventionValue)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(converted)
}
