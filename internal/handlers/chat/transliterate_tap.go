package chat

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"

	json "9router/proxy/internal/fastjson"
	"9router/proxy/internal/tokensaver/translit"
)

// The transliteration tap.
//
// The tap sits between the response path and the client. It buffers what the
// response path produced, transliterates the text it carries, and writes the
// result.
//
// Buffering is what makes the feature possible at all. A transliterated
// sentence can only be produced once the sentence is known: the romanization
// of a Chinese sentence depends on the words around it, and the cache is keyed
// on the whole sentence. A tap that rewrote each delta as it arrived would
// romanize fragments and split a sentence's rendering across several frames.
//
// The cost of buffering is latency, not correctness: the client receives the
// answer once it is complete instead of token by token. That is a real change
// to the streaming experience, so the tap is only installed when the operator
// opted the model in — a model that is not opted in keeps the token-by-token
// stream it had.
//
// The tap knows three response shapes and treats them all the same way: the
// text is extracted, transliterated, and written back into the same shape. The
// framing is never touched.

// translitTap rewrites the text of a response on its way to the client.
//
// It is installed only when the adapter is armed for the requested model.
type translitTap struct {
	http.ResponseWriter
	// ctx is the request context. The transliteration call needs it, and the
	// context carries the deadline that bounds the call.
	ctx context.Context
	// cfg is the resolved adapter configuration.
	cfg *translitConfig
	// handler owns the transliteration call.
	handler *ChatHandler
	// buf holds the response until it is complete.
	buf bytes.Buffer
	// header holds the headers the response path set, so they can be applied
	// to the real writer at write time.
	header http.Header
	// statusCode is the status the response path chose.
	statusCode int
	// committed records that the status line has gone out.
	committed bool
	// mu guards the buffer: a stream writes from one goroutine, but the
	// close path can run from another.
	mu sync.Mutex
}

// newTranslitTap wraps a response writer.
//
// The tap starts uncommitted: it holds the response path's headers and status
// until the body is written, because the disclaimer header can only be set
// once the transliteration outcome is known — and the outcome is only known
// once the text is complete.
func newTranslitTap(ctx context.Context, w http.ResponseWriter, h *ChatHandler, cfg *translitConfig) *translitTap {
	return &translitTap{
		ResponseWriter: w,
		ctx:            ctx,
		cfg:            cfg,
		handler:        h,
		header:         make(http.Header),
		statusCode:     http.StatusOK,
	}
}

// Header returns the header map the response path writes into.
func (t *translitTap) Header() http.Header { return t.header }

// WriteHeader records the status the response path chose. It does not send
// it: the status line goes out with the body, after the transliteration ran.
func (t *translitTap) WriteHeader(code int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.committed {
		return
	}
	t.statusCode = code
}

// Write buffers the response body.
func (t *translitTap) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.committed {
		return t.ResponseWriter.Write(b)
	}
	return t.buf.Write(b)
}

// Flush is a no-op: the tap holds the response, so there is nothing to flush
// yet. Flushing here would send the header before the disclaimer is known.
func (t *translitTap) Flush() {}

// Close writes the buffered response, transliterated.
//
// Close is where the work happens: the text is extracted from the buffered
// body, transliterated, written back into the same shape, and the headers go
// out with it.
//
// A transliteration that fails leaves the body untouched: the client receives
// the original bytes rather than nothing.
func (t *translitTap) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.committed {
		return nil
	}
	t.committed = true

	body := t.buf.Bytes()
	final := t.rewrite(body)
	// The headers the response path set are copied onto the real writer now
	// that the rewrite has decided what the response is. The disclaimer the
	// rewrite set is already there, and Add appends rather than replaces, so
	// the two cannot clobber each other.
	for k, vv := range t.header {
		for _, v := range vv {
			t.ResponseWriter.Header().Add(k, v)
		}
	}
	// The body length changes when the text is rewritten, so a length the
	// response path measured no longer describes the bytes written. Dropping
	// it is what keeps the response honest: a stale Content-Length would tell
	// the client to read more (or fewer) bytes than it receives.
	t.ResponseWriter.Header().Del("Content-Length")
	t.ResponseWriter.WriteHeader(t.statusCode)
	if len(final) > 0 {
		if _, err := t.ResponseWriter.Write(final); err != nil {
			return err
		}
	}
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

// rewrite transliterates the buffered body.
//
// The body may be a JSON document (Chat Completions, Anthropic Messages, the
// Responses shape) or an event stream (SSE). The two are handled apart, and
// anything else is relayed untouched.
func (t *translitTap) rewrite(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	if looksLikeEventStream(body) {
		return t.rewriteStream(body)
	}
	return t.rewriteJSON(body)
}

// rewriteJSON transliterates the text of a JSON response.
//
// The text fields are located by their wire names rather than by a full
// schema walk, so a provider's extra fields are carried over untouched and
// only the text the client reads changes.
func (t *translitTap) rewriteJSON(body []byte) []byte {
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return body
	}
	fields := collectJSONText(doc)
	if len(fields) == 0 {
		return body
	}
	texts := make([]string, len(fields))
	for i, f := range fields {
		texts[i] = f.value
	}
	joined := strings.Join(texts, "")
	if !translit.ContainsTranslatable(joined) {
		// The common case: an answer already in English or Indonesian. The
		// body is relayed byte for byte and no model is ever consulted.
		return body
	}
	outcome := t.handler.transliterate(t.ctx, t.cfg, joined)
	if !outcome.Changed || len(outcome.Replacements) == 0 {
		return body
	}
	// The rendering is per segment, so the joined text is split the same way
	// and each segment is replaced by its own rendering.
	setJSONText(fields, splitRenderedFields(joined, texts, outcome.Replacements))
	encoded, err := json.Marshal(doc)
	if err != nil {
		return body
	}
	translitSetDisclaimer(t.ResponseWriter, outcome.Scripts)
	return encoded
}

// splitRenderedFields distributes the rewritten text back over the text fields
// it was taken from.
//
// The fields are joined with an empty separator, so a field's offset in the
// joined text is its offset in the concatenation. The replacements are applied
// to the ORIGINAL text, because their offsets are the original's: a rendering
// is a different length than the text it replaces, so the offsets of the
// rewritten text are not the offsets the replacements name.
func splitRenderedFields(joined string, fields []string, reps []translit.Replacement) []string {
	out := make([]string, len(fields))
	pos := 0
	for i, f := range fields {
		end := pos + len(f)
		out[i] = translit.ApplyRange(joined, reps, pos, end)
		pos = end
	}
	return out
}

// rewriteStream transliterates the text of an event stream.
//
// Each event is decoded, its text is collected, and the events are rewritten
// with the rendering. The framing of every event — its name, its id, its
// comments — is carried over untouched, so a rewritten stream stays a valid
// event stream.
//
// The text of a stream is split across events, so the whole stream's text is
// rendered as one unit and written back into the events that carried it. That
// keeps a sentence's rendering inside the frames it belongs to.
func (t *translitTap) rewriteStream(body []byte) []byte {
	events := splitSSEEvents(body)
	if len(events) == 0 {
		return body
	}
	type frame struct {
		prefix []byte
		fields [][]byte
		// text is the frame's text, and parts is the same text split over the
		// text fields it was taken from. A frame usually has one text field,
		// and then the two are the same string.
		text  string
		parts []string
	}
	frames := make([]frame, 0, len(events))
	var allText []string
	for _, ev := range events {
		prefix, fields := splitSSEEvent(ev)
		payload := bytes.Join(fields, []byte("\n"))
		text, parts := ssePayloadTextParts(payload)
		frames = append(frames, frame{prefix: prefix, fields: fields, text: text, parts: parts})
		allText = append(allText, text)
	}
	joined := strings.Join(allText, "")
	if !translit.ContainsTranslatable(joined) {
		return body
	}
	outcome := t.handler.transliterate(t.ctx, t.cfg, joined)
	if !outcome.Changed || len(outcome.Replacements) == 0 {
		return body
	}
	parts := splitRenderedFrames(joined, allText, outcome.Replacements)
	var out bytes.Buffer
	for i, f := range frames {
		if f.text == "" {
			out.Write(f.prefix)
			for _, field := range f.fields {
				out.WriteString("data: ")
				out.Write(field)
				out.WriteByte('\n')
			}
			out.WriteString("\n")
			continue
		}
		payload := replaceSSEPayloadText(f.fields, f.parts, parts[i])
		out.Write(f.prefix)
		out.WriteString("data: ")
		out.Write(payload)
		out.WriteString("\n\n")
	}
	translitSetDisclaimer(t.ResponseWriter, outcome.Scripts)
	return out.Bytes()
}

// splitRenderedFrames distributes the rewritten text back over the frames
// that carried the original.
//
// The frames are joined with an empty separator, so a frame's offset in the
// joined text is its offset in the concatenation. The replacements are applied
// to the ORIGINAL, because their offsets are the original's. A sentence that
// straddles two frames is rendered once, in the frame it starts in.
func splitRenderedFrames(joined string, texts []string, reps []translit.Replacement) []string {
	out := make([]string, len(texts))
	pos := 0
	for i, t := range texts {
		end := pos + len(t)
		out[i] = translit.ApplyRange(joined, reps, pos, end)
		pos = end
	}
	return out
}

// installTranslitTap wraps the response writer when the transliteration
// adapter is armed for the requested model.
//
// The tap is installed only when the adapter applies, so a gateway that never
// heard of the feature keeps the exact response path it had: no buffering, no
// latency change, no scan.
//
// The returned closer flushes the buffered response. It must be called before
// the handler returns, or the client waits for a response that never arrives.
func (h *ChatHandler) installTranslitTap(ctx context.Context, w http.ResponseWriter, requestedModel string) (http.ResponseWriter, func()) {
	cfg := h.translitConfigFor(ctx, requestedModel)
	if cfg == nil {
		return w, func() {}
	}
	tap := newTranslitTap(ctx, w, h, cfg)
	return tap, func() { _ = tap.Close() }
}
