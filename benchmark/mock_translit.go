//go:build ignore
// Mock upstream for the transliteration benchmark.
//
// The stock mock always answers "Hello world", which is pure Latin script, so
// the transliteration adapter never has anything to do. This mock answers
// with the shape the benchmark asks for, so each measurement isolates one
// path:
//
//   - MOCK_CONTENT=latin   an ordinary Latin answer: the adapter must not
//     touch it, and the measurement is the overhead of the gate itself.
//   - MOCK_CONTENT=stray   a Latin answer with one foreign character in it:
//     the mechanical path, zero tokens.
//   - MOCK_CONTENT=foreign a whole answer in another script: the model path.
//
// The latency it adds is MOCK_LATENCY_MS, so the upstream is a known
// constant and the difference between two runs is the adapter's work.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// The answers the benchmark uses.
const (
	// latinAnswer is an ordinary answer with no foreign script in it.
	latinAnswer = "The gateway routes every request to the model that fits it best, and it caches what it can."
	// strayAnswer carries ONE foreign character inside a Latin sentence.
	// This is the mechanical path: the tables render it, no model is called.
	strayAnswer = "The gateway routes every request to the model that fits it best器, and it caches what it can."
	// foreignAnswer is a whole answer in Chinese: the model path.
	foreignAnswer = "前面的调用链断了，请查看日志。"
)

func answer() string {
	if os.Getenv("MOCK_UNIQUE") == "1" {
		// The unique marker goes INSIDE the sentence, before the full stop.
		// A marker after the full stop would be a second segment, and the
		// first segment - the one the cache is keyed on - would be the same
		// every time, so every request would be a cache hit and the
		// measurement would never reach the model.
		n := uniqueCounter.Add(1)
		return fmt.Sprintf("\u8bf7\u67e5\u770b\u65e5\u5fd7 %d\u3002", n)
	}
	switch os.Getenv("MOCK_CONTENT") {
	case "stray":
		return strayAnswer
	case "foreign":
		return foreignAnswer
	default:
		return latinAnswer
	}
}

// translitAnswer is what the mock replies with when the request is the
// adapter's own transliteration call.
//
// The adapter verifies its answer: a rendering that still carries the
// original script is rejected and retried. If the mock answered the
// transliteration call with the same foreign text it sends to the business
// request, the adapter would reject it every time and the measurement would
// report three retries instead of the real cost of one model call.
//
// The reply is Latin, so it passes the verification and the adapter accepts
// it on the first attempt.
const translitAnswer = "qian mian de diao yong lian duan le, qing cha kan ri zhi."

// uniqueCounter numbers the answers when MOCK_UNIQUE is set.
//
// With a fixed answer the adapter's cache holds it after the first request,
// and the measurement reports the cache path instead of the model path. A
// unique answer per request is what makes the cache miss every time, so the
// measurement shows what a cold cache costs.
var uniqueCounter atomic.Int64

// isTranslitCall reports whether the request is the adapter's own
// transliteration call rather than the business request.
//
// The adapter sends the text it wants romanized in a tagged block, so the
// tag is what tells the two apart.
func isTranslitCall(raw []byte) bool {
	return strings.Contains(string(raw), "<block index=")
}

func latency() time.Duration {
	ms, err := strconv.Atoi(envOr("MOCK_LATENCY_MS", "5"))
	if err != nil || ms < 0 {
		ms = 5
	}
	return time.Duration(ms) * time.Millisecond
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event, data string) {
	if event != "" {
		fmt.Fprintf(w, "event: %s\n", event)
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
	if flusher != nil {
		flusher.Flush()
	}
}

func main() {
	port := envOr("MOCK_PORT", "20199")
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(raw, &body)
		text := answer()
		if isTranslitCall(raw) {
			text = translitAnswer
		}
		time.Sleep(latency())
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			flusher, _ := w.(http.Flusher)
			writeSSE(w, flusher, "", fmt.Sprintf(`{"id":"mock-1","choices":[{"delta":{"role":"assistant","content":""},"index":0}],"model":"mock-model"}`))
			writeSSE(w, flusher, "", fmt.Sprintf(`{"id":"mock-1","choices":[{"delta":{"content":%q},"index":0}],"model":"mock-model"}`, text))
			writeSSE(w, flusher, "", `{"id":"mock-1","choices":[{"delta":{},"finish_reason":"stop","index":0}],"model":"mock-model"}`)
			writeSSE(w, flusher, "", `data: [DONE]`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		fmt.Fprintf(w, `{"id":"mock-1","choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop","index":0}],"model":"mock-model","usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`, text)
	})

	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(raw, &body)
		text := answer()
		if isTranslitCall(raw) {
			text = translitAnswer
		}
		time.Sleep(latency())
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			flusher, _ := w.(http.Flusher)
			writeSSE(w, flusher, "message_start", `{"type":"message_start","message":{"id":"mock-msg-1","type":"message","role":"assistant","model":"mock-model","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`)
			writeSSE(w, flusher, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			writeSSE(w, flusher, "content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text))
			writeSSE(w, flusher, "content_block_stop", `{"type":"content_block_stop","index":0}`)
			writeSSE(w, flusher, "message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`)
			writeSSE(w, flusher, "message_stop", `{"type":"message_stop"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		fmt.Fprintf(w, `{"id":"mock-msg-1","type":"message","role":"assistant","content":[{"type":"text","text":%q}],"model":"mock-model","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`, text)
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, "ok")
	})

	fmt.Fprintf(os.Stderr, "mock upstream on 127.0.0.1:%s content=%s latency=%s\n", port, os.Getenv("MOCK_CONTENT"), latency())
	if err := http.ListenAndServe("127.0.0.1:"+port, mux); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
