package chat

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	json "9router/proxy/internal/fastjson"
	"9router/proxy/internal/log"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/tokensaver/translit"
)

// The transliteration model call.
//
// The model is asked to render the segments the cache did not hold, in ONE
// request, and to answer with the rendered segments in the same order. One
// request per response keeps the latency at one round-trip while the tokens
// are spent only on the segments that actually needed rendering.
//
// The call goes through the same forward path as any other request, so the
// provider's own translation, headers and error handling all apply. The
// context carries the marker that keeps the adapter from transliterating its
// own output.

// translitCallModel performs one batched transliteration request.
//
// It returns the answer per segment index. The second result is false when
// the call failed, which ends the loop: the mechanical rendering is then what
// the client receives.
func (h *ChatHandler) translitCallModel(ctx context.Context, cfg *translitConfig, model string, need map[int]translit.Segment, order []int) (map[int]string, bool) {
	provider, wireModel, ok := h.translitProviderFor(ctx, model)
	if !ok {
		log.Warn("translit", "model unresolved", "model", model)
		return nil, false
	}
	segments := make([]translit.Segment, 0, len(order))
	for _, idx := range order {
		segments = append(segments, need[idx])
	}
	body := translitRequestBody(wireModel, cfg.Instruction, segments)

	// The call goes through the same forward path as any other request, so
	// the marker is what keeps the adapter from transliterating its own
	// output. The attempt count is one and the combo name is empty: this call
	// is a side operation and must not consume the business request's
	// failover budget or rotate the combo.
	callCtx := withTranslitCall(ctx)
	answer, err := h.translitForward(callCtx, provider, wireModel, body)
	if err != nil {
		log.Warn("translit", "model call failed", "model", model, "error", err.Error())
		return nil, false
	}
	parts := translitSplitAnswer(answer, len(segments))
	if len(parts) != len(segments) {
		// The model answered some blocks and not others. The blocks it did
		// answer are usable, so they are kept and only the missing ones are
		// retried: throwing the whole answer away would send a segment that
		// WAS rendered back to the caller in its original script.
		log.Warn("translit", "answer shape unexpected", "model", model, "blocks", len(parts), "want", len(segments))
	}
	out := make(map[int]string, len(segments))
	for i, idx := range order {
		if i >= len(parts) {
			continue
		}
		out[idx] = parts[i]
	}
	return out, true
}

// translitSplitAnswer splits a batched answer back into its blocks.
//
// The model is asked to repeat the numbered markers, and the split looks for
// them. A model that ignored the numbering and answered with one blob cannot
// be split reliably, so the answer is treated as a single block.
//
// A partial answer is split as far as it goes: a model that answered blocks
// one and two but dropped the marker for block three leaves the first two
// usable. Throwing the whole answer away because one marker is missing
// would send a segment that WAS rendered back to the caller in its original
// script.
func translitSplitAnswer(answer string, want int) []string {
	if want <= 1 {
		return []string{strings.TrimSpace(answer)}
	}
	parts := make([]string, 0, want)
	rest := answer
	for i := 1; i <= want; i++ {
		marker := fmt.Sprintf("--- %d ---", i)
		idx := strings.Index(rest, marker)
		if idx < 0 {
			// Some models drop the dashes and answer "1." or "1)".
			marker = fmt.Sprintf("\n%d.", i)
			idx = strings.Index(rest, marker)
			if idx < 0 {
				marker = fmt.Sprintf("\n%d)", i)
				idx = strings.Index(rest, marker)
			}
			if idx < 0 {
				// The marker is gone. Whatever was collected so far stands,
				// and the blocks that were never marked are simply absent:
				// the caller retries them.
				return parts
			}
		}
		start := idx + len(marker)
		var end int
		if i < want {
			nextMarker := fmt.Sprintf("--- %d ---", i+1)
			// The index is relative to the slice that starts at `start`, so it
			// is added back to become an offset into `rest`.
			rel := strings.Index(rest[start:], nextMarker)
			if rel < 0 {
				rel = strings.Index(rest[start:], fmt.Sprintf("\n%d.", i+1))
			}
			if rel < 0 {
				rel = strings.Index(rest[start:], fmt.Sprintf("\n%d)", i+1))
			}
			if rel < 0 {
				// The next marker is gone, so this block runs to the end of
				// the answer. Whatever was collected stands.
				end = len(rest)
			} else {
				end = start + rel
			}
		} else {
			end = len(rest)
		}
		parts = append(parts, strings.TrimSpace(rest[start:end]))
		// The block is consumed, so the next marker is searched from the end
		// of this one: `end` is already an absolute offset into `rest`.
		rest = rest[end:]
	}
	return parts
}

// translitForward sends the transliteration request upstream.
//
// It resolves a connection for the provider and posts the request through the
// same forward path the business request uses, so the provider's own
// translation, headers and error handling all apply.
func (h *ChatHandler) translitForward(ctx context.Context, provider, model string, body map[string]any) (string, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	var connID string
	var connData *ConnectionData
	if cfg, ok := knownProviderNoAuth(provider); ok {
		connData = &ConnectionData{
			APIKey:      cfg.DefaultAPIKey,
			Provider:    provider,
			ProxyPoolID: h.ResolveProviderProxyPoolID(provider),
		}
	} else {
		conn, cData, cerr := h.getBestConnectionWithContext(ctx, provider, "", nil, model)
		if cerr != nil {
			return "", cerr
		}
		if conn != nil {
			connID = conn.ID
		}
		connData = cData
	}
	rec := &responseBuffer{header: http.Header{}}
	params := forwardRequestParams{
		Ctx: ctx, W: rec, Provider: provider, Model: model,
		ConnectionID: connID, ConnData: connData, Body: payload, Attempts: 1,
		IsStream: false, TranslateResponse: false, Endpoint: "/v1/chat/completions",
	}
	if err := h.tryForwardWithConnection(params); err != nil {
		return "", err
	}
	return extractPanelText(rec.body.Bytes()), nil
}

// knownProviderNoAuth reports whether a provider can answer without a stored
// connection, which is how the free providers are reached.
func knownProviderNoAuth(provider string) (providerNoAuth, bool) {
	cfg, ok := providers.KnownProviders[provider]
	if !ok {
		return providerNoAuth{}, false
	}
	if !cfg.NoAuth && cfg.DefaultAPIKey == "" {
		return providerNoAuth{}, false
	}
	return providerNoAuth{DefaultAPIKey: cfg.DefaultAPIKey, Provider: provider}, true
}

// providerNoAuth is the connection data a provider that needs no stored
// account is reached with.
type providerNoAuth struct {
	DefaultAPIKey string
	Provider      string
}
