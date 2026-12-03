package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// A combo's own system prompt is a column on the combo row. A partial update
// - changing the routing strategy, say - carries no prompt, and the handler
// used to write the zero value of that field, so the saved prompt was wiped by
// an edit that never mentioned it.
//
// The field is now a pointer, so "absent" and "cleared" are different writes:
// absent leaves the stored prompt alone, and an explicit empty string clears
// it. These cases pin that distinction.

// updateCombo PUTs a payload at a seeded combo and returns the stored prompt.
func updateCombo(t *testing.T, h *DashboardHandler, id string, payload string) string {
	t.Helper()
	r := chi.NewRouter()
	r.Route("/api", func(r chi.Router) {
		r.Put("/combos/{id}", h.HandleUpdateCombo)
	})
	req := httptest.NewRequest(http.MethodPut, "/api/combos/"+id, bytes.NewReader([]byte(payload)))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body)
	}
	combo, err := h.Repo.GetComboById(id)
	if err != nil {
		t.Fatalf("read combo: %v", err)
	}
	if combo == nil {
		t.Fatal("combo vanished")
	}
	return combo.CustomPrompt
}

// An update that says nothing about the prompt must leave it alone.
func TestUpdateCombo_KeepsCustomPromptWhenAbsent(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["oc/space-bunny-free"]`, "fallback", "BE A TERSE ASSISTANT"); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)

	got := updateCombo(t, h, "c1", `{"strategy":"round-robin"}`)
	if got != "BE A TERSE ASSISTANT" {
		t.Errorf("customPrompt = %q, want it untouched by a strategy change", got)
	}
}

// An explicit empty string is how the operator clears the prompt, so it has to
// be written through.
func TestUpdateCombo_ClearsCustomPromptWhenSentEmpty(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["oc/space-bunny-free"]`, "fallback", "BE A TERSE ASSISTANT"); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)

	got := updateCombo(t, h, "c1", `{"customPrompt":""}`)
	if got != "" {
		t.Errorf("customPrompt = %q, want it cleared", got)
	}
}

// A new prompt replaces the old one.
func TestUpdateCombo_ReplacesCustomPromptWhenSent(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["oc/space-bunny-free"]`, "fallback", "OLD PROMPT"); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)

	got := updateCombo(t, h, "c1", `{"customPrompt":"NEW PROMPT"}`)
	if got != "NEW PROMPT" {
		t.Errorf("customPrompt = %q, want %q", got, "NEW PROMPT")
	}
}

// A combo that never had a prompt stays without one after a partial update.
func TestUpdateCombo_NoPromptStaysEmpty(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["oc/space-bunny-free"]`, "fallback", ""); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)

	got := updateCombo(t, h, "c1", `{"strategy":"smart"}`)
	if got != "" {
		t.Errorf("customPrompt = %q, want empty", got)
	}
}

// The create path is unchanged: a prompt given at create time is stored.
func TestCreateCombo_StoresCustomPrompt(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	r := chi.NewRouter()
	r.Route("/api", func(r chi.Router) {
		r.Post("/combos", h.HandleCreateCombo)
	})
	body := `{"name":"combo-new","models":["oc/space-bunny-free"],"customPrompt":"HELLO"}`
	req := httptest.NewRequest(http.MethodPost, "/api/combos", bytes.NewReader([]byte(body)))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	id, _ := payload["id"].(string)
	if id == "" {
		t.Fatalf("no id in response: %s", rec.Body)
	}
	combo, err := h.Repo.GetComboById(id)
	if err != nil {
		t.Fatalf("read combo: %v", err)
	}
	if combo.CustomPrompt != "HELLO" {
		t.Errorf("customPrompt = %q, want %q", combo.CustomPrompt, "HELLO")
	}
}
