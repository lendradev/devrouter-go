package proxy

import (
	"bytes"
	"strings"
	"testing"
)

// A Claude client reads the Messages protocol as an event sequence. It
// reports "Streaming response ended before any complete data was received"
// when the frames it receives are not that sequence.
//
// The relay exists because two upstream behaviours break it: a bare "data:"
// frame with no "event:" label, and a stream that ends before its terminal
// event.

func relayTo(t *testing.T, upstream string) string {
	t.Helper()
	var buf bytes.Buffer
	relay := &ClaudeRelay{W: &buf}
	if err := relay.Relay(strings.NewReader(upstream)); err != nil {
		t.Fatalf("relay returned %v", err)
	}
	return buf.String()
}

func TestClaudeRelay_LabelsBareDataFrameFromPayloadType(t *testing.T) {
	out := relayTo(t, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\"}}\n\n")
	if !strings.Contains(out, "event: message_start") {
		t.Fatalf("a bare data frame must be labelled with the payload's own type: %q", out)
	}
	if !strings.Contains(out, "data: {\"type\":\"message_start\"") {
		t.Fatalf("the payload must survive: %q", out)
	}
}

func TestClaudeRelay_DropsOpenAIDoneSentinel(t *testing.T) {
	out := relayTo(t, "data: {\"type\":\"message_stop\"}\n\ndata: [DONE]\n\n")
	if strings.Contains(out, "[DONE]") {
		t.Fatalf("the Anthropic dialect has no [DONE] sentinel: %q", out)
	}
	if !strings.Contains(out, "event: message_stop") {
		t.Fatalf("the terminal event must survive: %q", out)
	}
}

func TestClaudeRelay_ClosesTruncatedStreamWithInbandError(t *testing.T) {
	out := relayTo(t, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\"}}\n\n")
	if strings.Contains(out, "message_stop") {
		t.Fatalf("a truncation must not be closed with a fabricated message_stop: %q", out)
	}
	if !strings.Contains(out, "event: error") {
		t.Fatalf("a truncated stream must be closed with an in-band error: %q", out)
	}
}

func TestClaudeRelay_ReportsEmptyStreamAsIncomplete(t *testing.T) {
	out := relayTo(t, "")
	if !strings.Contains(out, "event: error") {
		t.Fatalf("a stream that delivered nothing must report the failure: %q", out)
	}
}

func TestClaudeRelay_RelaysUpstreamErrorFrame(t *testing.T) {
	out := relayTo(t, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"tool call and result not match\"}}\n\n")
	if !strings.Contains(out, "tool call and result not match") {
		t.Fatalf("the provider's own wording must reach the client: %q", out)
	}
	if !strings.Contains(out, "event: error") {
		t.Fatalf("the error must be relayed as an error event: %q", out)
	}
}

func TestClaudeRelay_KeepsHealthySequenceIntact(t *testing.T) {
	upstream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out := relayTo(t, upstream)
	for _, want := range []string{"event: message_start", "event: content_block_delta", "event: message_stop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the sequence must stay intact, %q missing from %q", want, out)
		}
	}
	if strings.Contains(out, "event: error") {
		t.Fatalf("a healthy stream must not carry an error frame: %q", out)
	}
}
