package chat

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/semanticcache"
	"9router/proxy/internal/translator"
)

func TestChatHandler_SemanticCacheHit(t *testing.T) {
	cache := semanticcache.New(semanticcache.Config{
		Enabled:    true,
		TTL:        time.Hour,
		MaxEntries: 100,
	}, nil)

	handler := &ChatHandler{
		SemanticCache: cache,
	}

	reqBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"Ping 123"}],"stream":false}`

	// Populate cache directly
	openAIReq := &translator.OpenAIRequest{
		Model: "gpt-4o",
		Messages: []translator.OpenAIMessage{
			{Role: "user", Content: "Ping 123"},
		},
	}
	cachedResp := []byte(`{"id":"chatcmpl-cached","choices":[{"message":{"role":"assistant","content":"Pong 123"}}]}`)
	_ = cache.Store(t.Context(), openAIReq, cachedResp, "application/json")

	// Now send request to HandleChatCompletions
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(reqBody))
	httpReq.Header.Set("Content-Type", "application/json")

	handler.HandleChatCompletions(rec, httpReq)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Cache") != "HIT" {
		t.Fatalf("expected X-Cache: HIT, got %s", rec.Header().Get("X-Cache"))
	}
	if rec.Header().Get("X-Semantic-Similarity") == "" {
		t.Fatalf("expected X-Semantic-Similarity header to be present")
	}
	if rec.Body.String() != string(cachedResp) {
		t.Fatalf("expected response body %s, got %s", cachedResp, rec.Body.String())
	}
}

func TestChatHandler_SemanticCacheDisabledByDefault(t *testing.T) {
	// Cache initialized with Enabled: false
	cache := semanticcache.New(semanticcache.Config{
		Enabled:    false,
		TTL:        time.Hour,
		MaxEntries: 100,
	}, nil)

	handler := &ChatHandler{
		SemanticCache: cache,
	}

	reqBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"Ping 123"}],"stream":false}`

	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(reqBody))
	httpReq.Header.Set("Content-Type", "application/json")

	handler.HandleChatCompletions(rec, httpReq)

	// Since cache is disabled and no upstream is configured, it should fail model resolution / 400 Bad Request, NOT hit cache
	if rec.Header().Get("X-Cache") == "HIT" {
		t.Fatal("cache hit occurred while cache was disabled")
	}
}

func TestChatHandler_CaptureWriterStoresCache(t *testing.T) {
	cache := semanticcache.New(semanticcache.Config{
		Enabled:    true,
		TTL:        time.Hour,
		MaxEntries: 100,
	}, nil)

	req := &translator.OpenAIRequest{
		Model: "gpt-4o",
		Messages: []translator.OpenAIMessage{
			{Role: "user", Content: "Store me"},
		},
	}

	rec := httptest.NewRecorder()
	capture := &cacheCaptureWriter{ResponseWriter: rec}
	capture.WriteHeader(http.StatusOK)
	_, _ = capture.Write([]byte(`{"result":"ok"}`))

	if capture.statusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", capture.statusCode)
	}
	if capture.body.String() != `{"result":"ok"}` {
		t.Fatalf("expected recorded body, got %s", capture.body.String())
	}

	err := cache.Store(t.Context(), req, capture.body.Bytes(), "application/json")
	if err != nil {
		t.Fatalf("failed to store: %v", err)
	}

	entry, score, hit := cache.Lookup(t.Context(), req)
	if !hit || score != 1.0 {
		t.Fatalf("expected hit, got %v (score %f)", hit, score)
	}
	if string(entry.ResponseBody) != `{"result":"ok"}` {
		t.Fatalf("expected cached body, got %s", string(entry.ResponseBody))
	}
}

// A cached answer is a response like any other: it goes through the
// transliteration adapter when the operator armed the model.
//
// The cache lookup happens before the adapter was installed, so the cached
// body was written straight to the client. An answer that carried a foreign
// script reached the client that way, unreadable, with no header saying
// anything had been transliterated.
func TestChatHandler_SemanticCacheHitIsTransliterated(t *testing.T) {
	cache := semanticcache.New(semanticcache.Config{
		Enabled:    true,
		TTL:        time.Hour,
		MaxEntries: 100,
	}, nil)
	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	settingsJSON := `{"transliteration":{"enabled":true,"models":["openai/gpt-4o-mini"],"targetModels":["gpt-4o"],"convention":"auto"}}`
	if _, err := database.Exec(`INSERT INTO settings (id, data) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`, settingsJSON); err != nil {
		t.Fatalf("failed to seed settings: %v", err)
	}
	handler := &ChatHandler{
		SemanticCache: cache,
		Repo:          db.NewRepo(database),
	}
	reqBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"Ping 123"}],"stream":false}`
	openAIReq := &translator.OpenAIRequest{
		Model: "gpt-4o",
		Messages: []translator.OpenAIMessage{
			{Role: "user", Content: "Ping 123"},
		},
	}
	// The cached answer carries Chinese, the way an upstream that slipped
	// into another script would leave it.
	cachedResp := []byte(`{"id":"chatcmpl-cached","choices":[{"message":{"role":"assistant","content":"你好世界"}}]}`)
	_ = cache.Store(t.Context(), openAIReq, cachedResp, "application/json")

	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(reqBody))
	httpReq.Header.Set("Content-Type", "application/json")
	handler.HandleChatCompletions(rec, httpReq)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, r := range body {
		if r > 127 {
			t.Fatalf("the cached answer still carries a foreign character: %q", body)
		}
	}
	// The mechanical rendering is what answers here: the pool model is not
	// reachable in a test, so the tables do the work. The syllables are
	// joined because the Chinese text carries no word spacing.
	if !strings.Contains(body, "nihaoshijie") {
		t.Errorf("the cached answer was not romanized: %q", body)
	}
}
