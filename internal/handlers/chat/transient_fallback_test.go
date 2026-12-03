package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"9router/proxy/internal/db"
)

// A gateway fault is not a verdict on the account. It used to be handled as
// if it were: 502/503/504 shared the 429 rule, so every blip consumed a step
// on the connection's rate-limit ladder, and the ladder only resets on a
// successful request - which a connection parked in cooldown can never
// produce. One afternoon of flaky networking left the account at the
// five-minute cap, and the account park took the whole key out of rotation
// for every model.
//
// The provider here is a custom openai-compatible node, which is where the
// operator saw it: a custom node has no provider-scoped rule to fall back
// on, so it always landed on the generic status rule.
func TestHandleAccountFallback_Transient503DoesNotParkTheAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(`{"error":{"message":"upstream proxy hiccup"}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{
		"apiKey":  "tok-transient",
		"baseUrl": srv.URL,
	})
	if _, err := database.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES ('conn-transient', 'openai-compatible-transient', 'api_key', 'Transient Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(connData),
	); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"some-model","messages":[{"role":"user","content":"ping"}]}`)
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(context.Background(), rec, "openai-compatible-transient", "some-model", "", body, false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected an error after the upstream answered 502")
	}

	// The account must stay in rotation: nothing about the key changed.
	until, parked := db.ConnectionCooldownUntil(connDataAfter(t, database, "conn-transient"))
	if parked {
		t.Errorf("a transient 502 must not park the account, got a cooldown until %s", until)
	}

	// And the backoff ladder must not have moved: it belongs to real rate
	// limits, and it only resets on a success.
	if level := repo.GetConnectionBackoffLevel(context.Background(), "conn-transient"); level != 0 {
		t.Errorf("a transient 502 must not advance the backoff level, got %d", level)
	}
}

// A real rate limit is the opposite case, and it must keep parking the
// account: the fix must not weaken the verdict that matters.
func TestHandleAccountFallback_RateLimitStillParksTheAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"rate limit reached"}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{
		"apiKey":  "tok-ratelimited",
		"baseUrl": srv.URL,
	})
	if _, err := database.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES ('conn-ratelimited', 'openai-compatible-ratelimited', 'api_key', 'Rate Limited Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(connData),
	); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"some-model","messages":[{"role":"user","content":"ping"}]}`)
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(context.Background(), rec, "openai-compatible-ratelimited", "some-model", "", body, false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected an error after the upstream answered 429")
	}

	if _, parked := db.ConnectionCooldownUntil(connDataAfter(t, database, "conn-ratelimited")); !parked {
		t.Error("a real 429 must still park the account")
	}
	if level := repo.GetConnectionBackoffLevel(context.Background(), "conn-ratelimited"); level == 0 {
		t.Error("a real 429 must advance the backoff level")
	}
}

// connDataAfter reads the connection's data blob back out of the database.
func connDataAfter(t *testing.T, database *sql.DB, connID string) string {
	t.Helper()
	var raw string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = ?`, connID).Scan(&raw); err != nil {
		t.Fatalf("read connection data: %v", err)
	}
	return raw
}
