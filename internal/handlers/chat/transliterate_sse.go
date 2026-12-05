package chat

import (
	"bytes"
	"strings"

	json "9router/proxy/internal/fastjson"
)

// The event-stream handling.
//
// An event stream carries the model's text in its data frames, and the
// framing around it — the event name, the id, the comments — must survive the
// rewrite untouched, or the stream stops being a valid stream.
//
// The text of a stream is spread over several frames, so the whole stream's
// text is rendered as one unit and written back into the frames that carried
// it. A sentence that straddles two frames keeps its rendering in the frame
// it starts in.

// looksLikeEventStream reports whether a body is an event stream.
func looksLikeEventStream(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return false
	}
	if trimmed[0] != 'd' && trimmed[0] != 'e' && trimmed[0] != ':' {
		return false
	}
	return bytes.Contains(body, []byte("data:"))
}

// splitSSEEvents splits a body into its complete events.
//
// A trailing fragment with no blank line after it is kept as its own event:
// it is the last thing the upstream sent, and dropping it would lose content.
func splitSSEEvents(body []byte) [][]byte {
	normalized := bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	var events [][]byte
	for {
		idx := bytes.Index(normalized, []byte("\n\n"))
		if idx < 0 {
			if len(bytes.TrimSpace(normalized)) > 0 {
				events = append(events, normalized)
			}
			break
		}
		events = append(events, normalized[:idx+2])
		normalized = normalized[idx+2:]
	}
	return events
}

// splitSSEEvent separates an event's non-data lines from its data fields.
func splitSSEEvent(event []byte) (prefix []byte, fields [][]byte) {
	for _, line := range bytes.Split(bytes.TrimRight(event, "\n"), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if bytes.HasPrefix(line, []byte(":")) {
			prefix = append(prefix, line...)
			prefix = append(prefix, '\n')
			continue
		}
		field, value, found := bytes.Cut(line, []byte(":"))
		if found && string(field) == "data" {
			fields = append(fields, bytes.TrimPrefix(value, []byte(" ")))
			continue
		}
		prefix = append(prefix, line...)
		prefix = append(prefix, '\n')
	}
	return prefix, fields
}

// ssePayloadText returns the model-visible text of an event payload.
//
// It covers the three wire formats the gateway serves: the OpenAI Chat
// Completions delta, the Anthropic content_block_delta, and the Responses
// output_text delta.
func ssePayloadText(payload []byte) string {
	text, _ := ssePayloadTextParts(payload)
	return text
}

// ssePayloadTextParts returns the model-visible text of an event payload and
// the same text split over the text fields it was taken from.
//
// The split matters because the fields are written back separately: a frame
// with two text fields needs to know which part of the rendering belongs to
// which field. The parts are the ORIGINAL field texts, so a replacement is
// distributed over them by their original lengths.
func ssePayloadTextParts(payload []byte) (string, []string) {
	var doc any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return "", nil
	}
	fields := collectJSONText(doc)
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f.value
	}
	return strings.Join(parts, ""), parts
}

// replaceSSEPayloadText writes a frame's replacement text back into its
// payload, keeping the payload's shape.
//
// The frame's ORIGINAL field texts are given as original, and the
// replacement is the whole text that belongs to the frame. The replacement
// is distributed over the fields by their original lengths, so a frame with
// two text fields gets two pieces of the rendering instead of the whole
// thing twice, or the whole thing in the first field and nothing in the
// second.
func replaceSSEPayloadText(fields [][]byte, original []string, text string) []byte {
	if len(fields) == 0 {
		return nil
	}
	payload := bytes.Join(fields, []byte("\n"))
	var doc any
	if err := json.Unmarshal(payload, &doc); err != nil {
		// A payload that is not JSON (a sentinel) carries no text and is
		// relayed untouched.
		return fields[0]
	}
	textFields := collectJSONText(doc)
	if len(textFields) == 0 {
		return fields[0]
	}
	setJSONText(textFields, distributeReplacement(text, original))
	encoded, err := json.Marshal(doc)
	if err != nil {
		return fields[0]
	}
	return encoded
}

// distributeReplacement spreads a replacement over the text fields of a
// frame, by the fields' original lengths.
//
// A frame usually carries exactly one text field, and then the whole
// replacement belongs to it. When there are more, the rendering is cut at
// the original boundaries: the first field takes the piece that matches its
// original share, and the last field takes whatever is left. The cut can
// land in the middle of a word, but a field that is empty loses its share
// of the answer, and that is worse.
func distributeReplacement(text string, original []string) []string {
	if len(original) == 0 {
		return []string{text}
	}
	if len(original) == 1 {
		return []string{text}
	}
	total := 0
	for _, o := range original {
		total += len(o)
	}
	if total == 0 {
		out := make([]string, len(original))
		out[0] = text
		return out
	}
	out := make([]string, len(original))
	pos := 0
	for i, o := range original {
		if i == len(original)-1 {
			out[i] = text[pos:]
			break
		}
		share := len(o) * len(text) / total
		if share > len(text)-pos {
			share = len(text) - pos
		}
		out[i] = text[pos : pos+share]
		pos += share
	}
	return out
}
