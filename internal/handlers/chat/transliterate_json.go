package chat

import (
	"fmt"
	"sort"
)

// The JSON text handling.
//
// A response body carries the model's text in named fields, and only that
// text may be rewritten. The helpers here locate those fields by their wire
// names and write the rendering back into the same place, so everything else
// in the body — ids, model names, finish reasons, usage counters — survives
// untouched.
//
// The collection is in DOCUMENT order: Go randomizes map iteration, so an
// unsorted walk would hand the strings back in a different order on every
// call, and the writer puts the replacements back by index.

// jsonTextField is one model-visible string inside a decoded response.
//
// The map and the key are what let the replacement be written back: the
// collector hands out where each string lives, and the writer puts the
// rendering into the same place.
type jsonTextField struct {
	// holder is the map the string lives in.
	holder map[string]any
	// key is the name the string is stored under.
	key string
	// value is the string as it was found.
	value string
	// path is where the field was found, for the log line that says which
	// fields the adapter saw.
	path string
}

// jsonTextKeys are the field names that carry the model-visible text.
//
// They are the text carriers of the three wire formats the gateway serves:
// the OpenAI Chat Completions delta and message content, the Anthropic
// content block text, and the Responses output text.
//
// The reasoning fields are in the list because the reasoning text is
// model-visible output too: a thinking block that slipped into a foreign
// script reaches the client through exactly the same path as the answer, and
// a client that displays the reasoning would show the unrendered script.
//
// The Anthropic thinking block is a special case. Its text is signed, and a
// rendering does not match the signature any more. A thinking block whose
// signature the gateway cannot validate is left alone rather than rewritten,
// because a rewritten thinking block is a block the upstream will refuse on
// the next turn.
var jsonTextKeys = []string{
	"content", "text", "output_text", "delta",
	"thinking", "reasoning_content", "reasoning",
}

// jsonTextContainers are the field names whose value holds more text fields.
//
// The list is deliberately explicit rather than "every key": a provider's
// extra fields must survive untouched, and only the text the client reads may
// be rewritten.
var jsonTextContainers = []string{
	"choices", "content", "parts", "output", "messages", "message",
	"content_block", "response", "delta", "input", "data",
}

// collectJSONText collects the model-visible strings of a decoded response.
//
// The fields are located by their wire names, so a provider's extra fields
// survive untouched and only the text the client reads is rewritten.
//
// The collection is in DOCUMENT order, and the map's members are visited in
// sorted key order: Go randomizes map iteration, so an unsorted walk would
// hand the strings back in a different order on every call — and the writer
// puts the replacements back by index.
func collectJSONText(doc any) []jsonTextField {
	var out []jsonTextField
	collectJSONTextInto(doc, &out)
	return out
}

func collectJSONTextInto(v any, out *[]jsonTextField) {
	collectJSONTextIntoPath(v, out, "")
}

func collectJSONTextIntoPath(v any, out *[]jsonTextField, path string) {
	switch t := v.(type) {
	case map[string]any:
		// An event that repeats the whole text is not a new piece of text.
		//
		// The Responses stream sends the answer twice: once as deltas, and
		// once at the end as a "done" event carrying the whole answer. Both
		// were collected, so the answer was counted twice and the offsets
		// after the deltas were wrong - which is how a foreign character
		// reached the client through the streaming path.
		if isRepeatingDoneEvent(t) {
			return
		}
		// The text-bearing fields of the three wire formats.
		for _, key := range jsonTextKeys {
			s, ok := t[key].(string)
			if !ok || s == "" {
				continue
			}
			*out = append(*out, jsonTextField{holder: t, key: key, value: s, path: path + "." + key})
		}
		// The containers are walked in sorted key order, so the collection is
		// stable across calls.
		//
		// A key that was already taken as a string is not walked again: the
		// "content" field carries either a string or a list of blocks, and
		// walking it twice would collect the same text twice.
		keys := make([]string, 0, len(jsonTextContainers))
		for _, key := range jsonTextContainers {
			if _, ok := t[key]; !ok {
				continue
			}
			if _, isString := t[key].(string); isString {
				continue
			}
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			collectJSONTextIntoPath(t[key], out, path+"."+key)
		}
	case []any:
		for i, item := range t {
			collectJSONTextIntoPath(item, out, fmt.Sprintf("%s[%d]", path, i))
		}
	}
}

// repeatingDoneEventTypes are the events that carry the whole text of a
// stream element after the deltas that already carried it.
//
// The Responses stream sends the answer as deltas and then repeats it whole
// in a "done" event, the same for the reasoning summary. Collecting the done
// event as if it were new text counts the answer twice.
var repeatingDoneEventTypes = map[string]bool{
	"response.output_text.done":               true,
	"response.reasoning_summary_text.done":    true,
	"response.content_part.done":              true,
	"response.output_item.done":               true,
	"response.reasoning_summary_part.done":    true,
	"response.reasoning_text.done":            true,
	"content_block_delta.done":                true,
}

// isRepeatingDoneEvent reports whether the payload repeats text the stream
// has already sent.
//
// Only the Responses events are listed. The Anthropic Messages stream sends
// a "content_block_stop" with no text at all, so there is nothing to repeat
// there, and the Chat Completions stream sends a final chunk whose content
// is empty.
func isRepeatingDoneEvent(doc map[string]any) bool {
	eventType, _ := doc["type"].(string)
	if eventType == "" {
		return false
	}
	return repeatingDoneEventTypes[eventType]
}

// setJSONText writes the replacement strings back into a decoded response.
//
// The strings are written in the order collectJSONText returned them, which is
// the document order the collector walked.
//
// A rendered thinking block loses its signature. The signature covers the
// text the upstream produced, and a rendering is not that text any more, so
// keeping the signature would hand the upstream a block whose signature does
// not match its content. An unsigned thinking block is dropped by the
// upstream's own rules, which is the safe outcome: the reasoning is not
// replayed, but the turn is not refused either.
func setJSONText(fields []jsonTextField, values []string) {
	for i, f := range fields {
		if i >= len(values) {
			return
		}
		if f.holder != nil {
			f.holder[f.key] = values[i]
			if f.key == "thinking" && values[i] != f.value {
				delete(f.holder, "signature")
			}
		}
	}
}
