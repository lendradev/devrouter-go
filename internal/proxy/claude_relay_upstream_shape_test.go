package proxy

import (
	"strings"
	"testing"
)

// The upstream the gateway talks to (ai.wildy.my.id) sends bare "data:" frames
// with no "event:" label, and ends with an OpenAI "[DONE]" sentinel. This is
// the exact shape the relay has to turn into a readable event sequence.
func TestClaudeRelay_MatchesLiveUpstreamShape(t *testing.T) {
	upstream := `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":1973,"output_tokens":18}}

data: {"type":"message_stop"}

data: [DONE]

`
	var b strings.Builder
	r := &ClaudeRelay{W: &b}
	if err := r.Relay(strings.NewReader(upstream)); err != nil {
		t.Fatalf("relay: %v", err)
	}
	out := b.String()
	t.Logf("relayed:\n%s", out)
	for _, want := range []string{"event: content_block_delta", "event: content_block_stop", "event: message_delta", "event: message_stop"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "[DONE]") {
		t.Error("the [DONE] sentinel must not reach the Anthropic client")
	}
	if strings.Contains(out, "event: error") {
		t.Error("a stream that reached message_stop is not a failure")
	}
}
