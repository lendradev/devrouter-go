package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/db"
)

// The transliteration adapter's end-to-end tests.
//
// They go through the real request path, because that is where the properties
// that matter live: a clean answer must cost nothing, a foreign-script answer
// must be rendered, a repeated answer must not be paid for twice, and a
// stream must stay a valid stream.

// translitCounter counts the calls the transliteration model received.
type translitCounter struct {
	calls atomic.Int64
	// bodies holds the requests the model received, so a test can assert what
	// was asked for.
	bodies []string
}

// seedTranslitSettings arms the adapter for one model, pointing it at the
// transliteration model.
func seedTranslitSettings(t *testing.T, repo *db.Repo, targetModel, translitModel string) {
	t.Helper()
	err := repo.UpdateSettingsRaw(map[string]any{
		"transliteration": map[string]any{
			"enabled":      true,
			"models":       []string{translitModel},
			"targetModels": []string{targetModel},
			"convention":   "auto",
		},
	})
	if err != nil {
		t.Fatalf("seed transliteration settings: %v", err)
	}
}

// seedTranslitComboSettings arms the adapter for one combo.
func seedTranslitComboSettings(t *testing.T, repo *db.Repo, comboName, translitModel string) {
	t.Helper()
	err := repo.UpdateSettingsRaw(map[string]any{
		"transliteration": map[string]any{
			"enabled":      true,
			"models":       []string{translitModel},
			"targetCombos": []string{comboName},
			"convention":   "auto",
		},
	})
	if err != nil {
		t.Fatalf("seed transliteration settings: %v", err)
	}
}

// upstreamFor returns a server that answers with the given content, and a
// counter of the requests it received.
func upstreamFor(t *testing.T, content string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":` +
			mustJSONString(content) + `},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// mustJSONString renders a string as a JSON string literal.
func mustJSONString(s string) string {
	encoded, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

// TestTranslitCleanResponseMakesNoModelCall is the property the operator is
// paying for: an answer that is already in English or Indonesian costs a scan
// and nothing else.
func TestTranslitCleanResponseMakesNoModelCall(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream, answerCalls := upstreamFor(t, "The deployment finished without errors.")
	translitUpstream, translitCalls := upstreamFor(t, "qian mian de diao yong lian duan le")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	seedTranslitSettings(t, repo, "deepseek/deepseek-chat", "groq/qwen3-32b")

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := answerCalls.Load(); got != 1 {
		t.Fatalf("the answer upstream was called %d times, want 1", got)
	}
	if got := translitCalls.Load(); got != 0 {
		t.Fatalf("the transliteration model was called %d times on a clean answer, want 0", got)
	}
	if !strings.Contains(rec.Body.String(), "deployment finished") {
		t.Fatalf("the answer was not served intact: %s", rec.Body.String())
	}
	if got := rec.Header().Get(TransliterationHeader); got != "" {
		t.Fatalf("a clean answer must carry no disclaimer, got %q", got)
	}
}

// TestTranslitForeignScriptTriggersOneTranslation proves the feature fires
// exactly once on a foreign-script answer.
func TestTranslitForeignScriptTriggersOneTranslation(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream, _ := upstreamFor(t, "前面的调用链断了，所以请求失败了。")
	translitUpstream, translitCalls := upstreamFor(t, "qian mian de diao yong lian duan le, suo yi qing qiu shi bai le.")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	seedTranslitSettings(t, repo, "deepseek/deepseek-chat", "groq/qwen3-32b")

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))

	if got := translitCalls.Load(); got != 1 {
		t.Fatalf("the transliteration model was called %d times, want 1", got)
	}
	body := rec.Body.String()
	if strings.Contains(body, "前面的调用链断了") {
		t.Fatalf("the foreign text was not rendered: %s", body)
	}
	if !strings.Contains(body, "qian mian de diao yong lian duan le") {
		t.Fatalf("the rendering was not served: %s", body)
	}
	if got := rec.Header().Get(TransliterationHeader); got == "" {
		t.Fatal("a transliterated answer must carry the disclaimer header")
	}
	if got := rec.Header().Get("X-9Router-Transliteration-Notice"); !strings.Contains(got, "transliterated") {
		t.Fatalf("the notice must describe a transliteration, got %q", got)
	}
}

// TestTranslitSecondIdenticalRequestIsServedFromCache is the property the
// operator is paying for: a repeated answer must not cost tokens again.
func TestTranslitSecondIdenticalRequestIsServedFromCache(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream, _ := upstreamFor(t, "前面的调用链断了。")
	translitUpstream, translitCalls := upstreamFor(t, "qian mian de diao yong lian duan le.")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	seedTranslitSettings(t, repo, "deepseek/deepseek-chat", "groq/qwen3-32b")

	handler := NewChatHandler(repo)
	for i := range 2 {
		rec := httptest.NewRecorder()
		handler.HandleChatCompletions(rec,
			httptest.NewRequest("POST", "/chat/completions",
				strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "qian mian de diao yong lian duan le") {
			t.Fatalf("request %d: the rendering was not served: %s", i, rec.Body.String())
		}
	}
	if got := translitCalls.Load(); got != 1 {
		t.Fatalf("the transliteration model was called %d times across two identical requests, want 1", got)
	}
}

// TestTranslitStreamStaysValidSSE proves the stream framing survives the
// rewrite.
func TestTranslitStreamStaysValidSSE(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"前面的调用链断了。\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer answerUpstream.Close()
	translitUpstream, _ := upstreamFor(t, "qian mian de diao yong lian duan le.")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	seedTranslitSettings(t, repo, "deepseek/deepseek-chat", "groq/qwen3-32b")

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":true}`)))

	body := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q: %s", ct, body)
	}
	// Every frame must still be a well-formed SSE event.
	for _, event := range strings.Split(body, "\n\n") {
		trimmed := strings.TrimSpace(event)
		if trimmed == "" {
			continue
		}
		for _, line := range strings.Split(trimmed, "\n") {
			if line == "" {
				continue
			}
			if !strings.HasPrefix(line, "data:") && !strings.HasPrefix(line, "event:") && !strings.HasPrefix(line, ":") && !strings.HasPrefix(line, "id:") {
				t.Fatalf("malformed SSE line %q in:\n%s", line, body)
			}
		}
	}
	// Every data frame that carries JSON must still be JSON.
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(payload), &frame); err != nil {
			t.Fatalf("SSE frame is not valid JSON: %q: %v", payload, err)
		}
	}
	if strings.Contains(body, "前面的调用链断了") {
		t.Fatalf("the foreign text was not rendered in the stream:\n%s", body)
	}
	if !strings.Contains(body, "qian mian de diao yong lian duan le") {
		t.Fatalf("the rendering was not served in the stream:\n%s", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("the stream lost its terminator:\n%s", body)
	}
}

// TestTranslitCodeBlockStaysByteIdentical proves the mixed case: the prose is
// rendered and the code block is untouched.
func TestTranslitCodeBlockStaysByteIdentical(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	code := "```go\nfunc main() {\n\tprintln(\"前\")\n}\n```"
	answerUpstream, _ := upstreamFor(t, "前面的说明。\n\n"+code+"\n")
	translitUpstream, _ := upstreamFor(t, "qian mian de shuo ming.")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	seedTranslitSettings(t, repo, "deepseek/deepseek-chat", "groq/qwen3-32b")

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))

	body := rec.Body.String()
	if !strings.Contains(body, "println") {
		t.Fatalf("the code block was lost:\n%s", body)
	}
	// The code block's foreign character must survive byte for byte. The body
	// is JSON, so the quotes around it are escaped.
	if !strings.Contains(body, `\"前\"`) {
		t.Fatalf("the code block was not left byte-identical:\n%s", body)
	}
}

// TestTranslitOptOutLeavesAnswerUntouched proves the feature is opt-in: a
// model the operator did not name is served byte for byte.
func TestTranslitOptOutLeavesAnswerUntouched(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream, _ := upstreamFor(t, "前面的调用链断了。")
	translitUpstream, translitCalls := upstreamFor(t, "qian mian de diao yong lian duan le.")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	// The operator armed the adapter for a DIFFERENT model.
	seedTranslitSettings(t, repo, "groq/qwen3-32b", "groq/qwen3-32b")

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))

	if got := translitCalls.Load(); got != 0 {
		t.Fatalf("the transliteration model was called %d times on an opted-out model, want 0", got)
	}
	if !strings.Contains(rec.Body.String(), "前面的调用链断了") {
		t.Fatalf("an opted-out answer must be served untouched: %s", rec.Body.String())
	}
	if got := rec.Header().Get(TransliterationHeader); got != "" {
		t.Fatalf("an opted-out answer must carry no disclaimer, got %q", got)
	}
}

// TestTranslitGlossaryCostsNoModelCall proves the zero-token path: a response
// the glossary fully covers is served without any model call.
func TestTranslitGlossaryCostsNoModelCall(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	answerUpstream, _ := upstreamFor(t, "前面的调用链断了。")
	translitUpstream, translitCalls := upstreamFor(t, "unused")

	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	insert := func(id, provider, name, baseURL string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, provider, name, string(data)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("mock-answer", "deepseek", "Answer", answerUpstream.URL)
	insert("mock-translit", "groq", "Translit", translitUpstream.URL)

	err := repo.UpdateSettingsRaw(map[string]any{
		"transliteration": map[string]any{
			"enabled":      true,
			"models":       []string{"groq/qwen3-32b"},
			"targetModels": []string{"deepseek/deepseek-chat"},
			"glossary": map[string]any{
				"前面的调用链断了": "qian mian de diao yong lian duan le",
			},
		},
	})
	if err != nil {
		t.Fatalf("seed transliteration settings: %v", err)
	}

	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hi"}],"stream":false}`)))

	if got := translitCalls.Load(); got != 0 {
		t.Fatalf("a glossary-covered answer must cost no model call, got %d", got)
	}
	if !strings.Contains(rec.Body.String(), "qian mian de diao yong lian duan le") {
		t.Fatalf("the glossary rendering was not served: %s", rec.Body.String())
	}
	if got := rec.Header().Get(TransliterationHeader); got == "" {
		t.Fatal("a glossary-covered answer must still carry the disclaimer")
	}
}
