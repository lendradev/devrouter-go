package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// The folder layout is visual bookkeeping, but it has to survive a save and
// a reload like any other saved thing - otherwise the operator re-sorts the
// members on every visit.
//
// It is also written by a separate column, so a partial update that says
// nothing about the layout must leave it alone.

const layout = `{"groups":[{"name":"Fast"}],"assignment":{"a/one":"Fast"}}`

// updateLayout PUTs a payload at a combo and returns the stored layout.
func updateLayout(t *testing.T, h *DashboardHandler, id string, payload string) string {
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
	return combo.Grouping
}

// A layout sent with a save is stored.
func TestUpdateCombo_StoresGrouping(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["a/one","b/two"]`, "fallback", ""); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)

	got := updateLayout(t, h, "c1", layoutPayload(t, layout))
	if got != layout {
		t.Errorf("grouping = %q, want %q", got, layout)
	}
}

// An update that says nothing about the layout must not disturb it. This is
// the same "absent is not cleared" rule the prompt follows.
func TestUpdateCombo_KeepsGroupingWhenAbsent(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["a/one","b/two"]`, "fallback", ""); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)
	if err := repo.SetComboGrouping("c1", layout); err != nil {
		t.Fatalf("seed grouping: %v", err)
	}

	got := updateLayout(t, h, "c1", `{"strategy":"round-robin"}`)
	if got != layout {
		t.Errorf("grouping = %q, want it untouched", got)
	}
}

// An explicit empty string clears the layout.
func TestUpdateCombo_ClearsGroupingWhenSentEmpty(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateCombo("c1", "combo-a", "", `["a/one"]`, "fallback", ""); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	h := NewDashboardHandler(repo)
	if err := repo.SetComboGrouping("c1", layout); err != nil {
		t.Fatalf("seed grouping: %v", err)
	}

	got := updateLayout(t, h, "c1", `{"grouping":""}`)
	if got != "" {
		t.Errorf("grouping = %q, want it cleared", got)
	}
}

// A combo created with a layout stores it.
func TestCreateCombo_StoresGrouping(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	r := chi.NewRouter()
	r.Route("/api", func(r chi.Router) {
		r.Post("/combos", h.HandleCreateCombo)
	})
	body := layoutPayload(t, layout, "combo-new")
	req := httptest.NewRequest(http.MethodPost, "/api/combos", bytes.NewReader([]byte(body)))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body)
	}
	combo, err := h.Repo.GetComboByName("combo-new")
	if err != nil {
		t.Fatalf("read combo: %v", err)
	}
	if combo == nil {
		t.Fatal("combo not created")
	}
	if combo.Grouping != layout {
		t.Errorf("grouping = %q, want %q", combo.Grouping, layout)
	}
}

// layoutPayload builds a request body carrying the layout as a JSON string
// field. The layout is itself JSON, so it has to be escaped into the body
// rather than pasted in.
func layoutPayload(t *testing.T, layout string, name ...string) string {
	t.Helper()
	payload := map[string]any{"grouping": layout}
	if len(name) > 0 {
		payload["name"] = name[0]
		payload["models"] = []string{"a/one"}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	return string(encoded)
}
