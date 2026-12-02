package proxy

import (
	"bytes"
	json "encoding/json/v2"
	"io"
	"net/http"
	"strings"
)

// ClaudeFrame is one Messages frame ready to be relayed.
type ClaudeFrame struct {
	// Type is the event label. Empty means the frame is written as a bare
	// "data:" line.
	Type string
	// Payload is the bare JSON payload, with no "data:" prefix.
	Payload []byte
}

// ClaudeRelay relays an Anthropic Messages event stream to a Claude client.
//
// The relay exists because the Messages protocol is read as an EVENT SEQUENCE:
// Claude Code expects message_start -> content_block_* -> message_delta ->
// message_stop, each frame labelled "event: <type>", and it reports
// "Streaming response ended before any complete data was received" when the
// stream ends without that sequence.
//
// Two upstream behaviours break that contract, and both are handled here:
//
//  1. A provider that sends bare "data:" frames with no "event:" label. The
//     Messages protocol names every event in the payload's own "type" field, so
//     the label is taken from there.
//
//  2. A stream that ends before the terminal event. The status is already on
//     the wire, so the failure is reported in-band as an Anthropic error
//     event. A fabricated message_stop is NOT written: it would make a
//     truncation look like a served answer.
//
// An upstream "event: error" frame ends the turn and is relayed as it
// arrived, so the client sees the provider's own wording.
type ClaudeRelay struct {
	// W is the writer the frames go to. It is an io.Writer so the relay can
	// sit behind a HeartbeatWriter, which wraps the response writer and adds
	// the keep-alive comments.
	W io.Writer
	// Flusher flushes after each frame. Optional.
	Flusher http.Flusher
	// Frames maps one upstream payload into the frames to relay. It is where
	// the tool-name decloaker sits: a fitted tool name has to be restored on
	// the way out, and a decoy tool call is split into a text block plus a
	// notice. A nil Frames relays the payload unchanged, with the label
	// taken from the upstream's own "event:" line or from the payload's
	// "type" field.
	Frames func(payload []byte) []ClaudeFrame
	// OnFrame is called for every payload relayed, before it is written.
	// Optional.
	OnFrame func(payload []byte)
	// OnUsage is called for every payload relayed, after OnFrame.
	// Optional.
	OnUsage func(payload []byte)

	sawTerminal     bool
	sawMessageStart bool
	// sawMessageDelta records that a message_delta was relayed. It is not the
	// same as sawTerminal: a stream that ends after message_delta but before
	// message_stop was cut short, and the client is owed the failure.
	sawMessageDelta bool
}

// ClaudeEventTypeOf returns the event name a Messages payload names in its
// own "type" field, or "" when the payload names none.
//
// The scan is deliberately shallow: the top-level "type" is the event name,
// and a nested "type" (inside content_block or delta) is not.
func ClaudeEventTypeOf(payload []byte) string {
	return extractClaudeEventType(string(payload))
}

// extractClaudeEventType parses the top-level "type" field value from an SSE
// JSON payload without unmarshaling the whole document. Nested "type" keys
// (e.g. inside content_block or delta objects) are ignored by tracking brace
// depth.
func extractClaudeEventType(payload string) string {
	depth := 0
	inStr := false
	esc := false
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		if esc {
			esc = false
			continue
		}
		if inStr {
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
			if depth == 1 && strings.HasPrefix(payload[i:], `"type":`) {
				v := strings.TrimLeft(payload[i+len(`"type":`):], " \t")
				if strings.HasPrefix(v, `"`) {
					v = v[1:]
					if end := strings.IndexByte(v, '"'); end >= 0 {
						return v[:end]
					}
				}
			}
		case '{':
			depth++
		case '}':
			depth--
		}
	}
	return ""
}

// Relay reads the upstream event stream and writes it to the client.
//
// It returns the scan error. A stream that ended without the terminal event
// is closed with an in-band Anthropic error event, so the client sees a
// failure rather than an empty turn.
func (r *ClaudeRelay) Relay(upstream io.Reader) error {
	scanErr := ScanStreamEvents(upstream, func(ev SSEEvent) bool {
		if len(ev.Data) == 0 {
			return true
		}
		frames := r.frames(ev)
		for _, frame := range frames {
			if len(frame.Payload) == 0 {
				continue
			}
			// The Anthropic dialect has no "[DONE]" sentinel: the turn ends
			// with message_stop. A provider that sends it anyway (MiniMax's
			// mavis gateway does) puts a frame on the wire that a client
			// parsing every data frame as JSON cannot read, so it is
			// dropped rather than relayed.
			if isClaudeDoneSentinel(frame.Payload) {
				continue
			}
			evType := frame.Type
			if evType == "" {
				evType = ClaudeEventTypeOf(frame.Payload)
			}
			switch evType {
			case "message_start":
				r.sawMessageStart = true
			case "message_delta":
				// A message_delta reports the top-level changes of the final
				// message (stop_reason, cumulative usage). It does not
				// terminate the turn: the spec has a message_stop after it,
				// and a client reads the sequence, not the last frame it
				// happens to have received.
				r.sawMessageDelta = true
			case "message_stop":
				r.sawTerminal = true
			case "error":
				// An upstream error frame ends the turn. It is relayed in the
				// Anthropic error shape so the client can read it, and the
				// stream is not closed with a fabricated terminal after it.
				r.write("error", ClaudeErrorPayload(frame.Payload))
				return false
			}
			// A provider that answers HTTP 200 with an error in the stream
			// carries it as a plain data frame (MiniMax's mavis gateway
			// does). Relayed as it is, the client would read the raw JSON as
			// an event it does not know; it has to become an error event.
			if code, message, isError := DetectInbandSSEError(append([]byte("data: "), frame.Payload...)); isError {
				r.write("error", ClaudeErrorDocument(code, UnwrapNestedStreamError(message)))
				return false
			}
			r.write(evType, frame.Payload)		}
		return true
	})

	if !r.sawTerminal {
		code, message := ClassifyStreamAbort(scanErr)
		if !r.sawMessageStart {
			// Nothing was delivered at all: the client would read the
			// in-band error as a stream that produced no event, which is
			// the failure it reports as "ended before any complete data
			// was received".
			message = InbandStreamErrorMessage + ": " + message
		} else if r.sawMessageDelta {
			// The turn got as far as its final message_delta and then
			// stopped. The client is reading a sequence, so a stream that
			// ends without message_stop is a turn that never finished —
			// and without the in-band error it looks like a served answer
			// that simply has no closing frame.
			message = InbandStreamErrorMessage + ": " + message
		}
		// The frame is written whole: BuildStreamErrorBytes already carries
		// the "event: error" label and the Anthropic error document, so
		// wrapping it in another frame would nest one inside the other.
		r.writeRaw(BuildStreamErrorBytes(code, message, SSEFormatClaude))
	}
	return scanErr
}

// frames maps one upstream event into the frames to relay.
func (r *ClaudeRelay) frames(ev SSEEvent) []ClaudeFrame {
	if r.Frames != nil {
		return r.Frames(ev.Data)
	}
	return []ClaudeFrame{{Type: ev.Event, Payload: ev.Data}}
}
// write puts one frame on the wire.
func (r *ClaudeRelay) write(evType string, payload []byte) {
	if r.OnFrame != nil {
		r.OnFrame(payload)
	}
	if r.OnUsage != nil {
		r.OnUsage(payload)
	}
	var frame []byte
	if evType != "" {
		frame = append([]byte("event: "+evType+"\ndata: "), payload...)
	} else {
		frame = append([]byte("data: "), payload...)
	}
	frame = append(frame, '\n', '\n')
	_, _ = r.W.Write(frame)
	if r.Flusher != nil {
		r.Flusher.Flush()
	}
}

// writeRaw puts bytes on the wire that already carry their own SSE framing.
func (r *ClaudeRelay) writeRaw(frame []byte) {
	_, _ = r.W.Write(frame)
	if r.Flusher != nil {
		r.Flusher.Flush()
	}
}

// UnwrapNestedStreamError digs the provider's own message out of a message
// that carries a whole event stream.
//
// A gateway upstream that answers a failed turn with its own event stream
// nests that stream inside the error message: the message reads
// "data: {\"type\":\"error\",...}\n\ndata: [DONE]". The client needs the
// provider's own wording — "invalid param: invalid image content (2013)" —
// and the raw stream is noise that also breaks a client that renders the
// message. The gateway's own prefix is dropped with it, so what remains is
// the provider's message.
func UnwrapNestedStreamError(message string) string {
	idx := strings.Index(message, "data: ")
	if idx < 0 {
		return message
	}
	// The nested stream is a sequence of SSE frames. The first frame is a JSON
	// document and the frames after it are the gateway's own closing sentinel,
	// so the document is read as the first balanced JSON object in the
	// remainder: the newline between the frames is a real newline once the
	// outer JSON has been decoded, so splitting on it is not reliable.
	rest := message[idx+len("data: "):]
	frame, ok := firstJSONObject(rest)
	if !ok {
		return message
	}
	var envelope struct {
		Type  string `json:"type"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil || envelope.Error == nil {
		return message
	}
	if msg := strings.TrimSpace(envelope.Error.Message); msg != "" {
		return msg
	}
	return message
}

// firstJSONObject returns the first balanced JSON object in b, or nil when
// there is none.
func firstJSONObject(b string) ([]byte, bool) {
	start := strings.IndexByte(b, '{')
	if start < 0 {
		return nil, false
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(b); i++ {
		c := b[i]
		if esc {
			esc = false
			continue
		}
		if inStr {
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(b[start : i+1]), true
			}
		}
	}
	return nil, false
}
// ClaudeErrorPayload renders an upstream error payload as the Anthropic error
// document {"type":"error","error":{...}}.
//
// A payload that already is that document is relayed unchanged: its message
// and code are the provider's own, and reshaping them would lose the code the
// client matches on.
func ClaudeErrorPayload(payload []byte) []byte {
	trimmed := bytes.TrimSpace(payload)
	var envelope struct {
		Type  string `json:"type"`
		Error *struct {
			Message string         `json:"message"`
			Type    string         `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &envelope); err == nil && envelope.Type == "error" && envelope.Error != nil {
		// The message of a gateway upstream carries its own event stream
		// when it answers a failed turn with one. The client needs the
		// provider's wording, so the nested stream is unwrapped out of it.
		unwrapped := UnwrapNestedStreamError(envelope.Error.Message)
		if unwrapped == envelope.Error.Message {
			return trimmed
		}
		detail := claudeErrorDetail{
			Message: unwrapped,
			Type:    envelope.Error.Type,
			Code:    envelope.Error.Code,
		}
		if detail.Type == "" {
			detail.Type = "invalid_request_error"
		}
		out, mErr := json.Marshal(claudeErrorDocument{Type: "error", Error: detail})
		if mErr != nil {
			return trimmed
		}
		return out
	}
	// A payload that is not already the Anthropic shape is reshaped, so the
	// client reads a document it knows instead of one it has to guess at. The
	// provider's own code is carried over: it is what the client matches on
	// (MiniMax's 2013 for a broken tool pairing, for one).
	var carrier struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(trimmed, &carrier)
	if carrier.Error != nil && strings.TrimSpace(carrier.Error.Message) != "" {
		detail := claudeErrorDetail{
			Message: UnwrapNestedStreamError(carrier.Error.Message),
			Type:    carrier.Error.Type,
			Code:    carrier.Error.Code,
		}
		if detail.Type == "" {
			detail.Type = "invalid_request_error"
		}
		out, mErr := json.Marshal(claudeErrorDocument{Type: "error", Error: detail})
		if mErr == nil {
			return out
		}
	}
	_, message, found := DetectInbandSSEError(append([]byte("data: "), trimmed...))
	if !found {
		message = strings.TrimSpace(string(trimmed))
	}
	return ClaudeErrorDocument(http.StatusBadGateway, UnwrapNestedStreamError(message))
}

// claudeErrorDocument is the Anthropic error document.
type claudeErrorDocument struct {
	Type  string           `json:"type"`
	Error claudeErrorDetail `json:"error"`
}

// claudeErrorDetail is the error object inside the Anthropic error document.
type claudeErrorDetail struct {
	Message string         `json:"message"`
	Type    string         `json:"type"`
	Code    any    `json:"code,omitempty"`
}

// ClaudeErrorDocument renders a failure as the Anthropic error document
// {"type":"error","error":{...}}.
//
// The provider's own message is carried over: the code is what the client
// matches on (MiniMax's 2013 for a broken tool pairing, for one), and
// reshaping it away would leave the client with nothing to act on.
func ClaudeErrorDocument(code int, message string) []byte {
	typ := "invalid_request_error"
	errCode := ""
	switch {
	case code == 499:
		typ = "invalid_request_error"
		errCode = "request_aborted"
	case code == 504:
		typ = "server_error"
		errCode = "gateway_timeout"
	case code >= 500:
		typ = "server_error"
		errCode = "upstream_error"
	}
	detail := claudeErrorDetail{
		Message: message,
		Type:    typ,
	}
	if errCode != "" {
		detail.Code = errCode
	}
	out, err := json.Marshal(claudeErrorDocument{Type: "error", Error: detail})
	if err != nil {
		return []byte(`{"type":"error","error":{"type":"server_error","message":"upstream stream failed"}}`)
	}
	return out
}

// isClaudeDoneSentinel reports whether a payload is the OpenAI dialect's
// "[DONE]" sentinel.
func isClaudeDoneSentinel(payload []byte) bool {
	return bytes.Equal(bytes.TrimSpace(payload), []byte("[DONE]"))
}
