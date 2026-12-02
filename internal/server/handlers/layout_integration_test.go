//go:build integration

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"profitofexile/internal/lab"
)

// patchRoomFixture stores today's Normal layout holding the 2026-11-29 Uber
// room 7 shape (exits N>9, W>8, NW>10, secret passage to 12) and returns a
// router serving PatchRoom against it. PatchRoom only edits today's row, so the
// fixture takes that row's place and puts any row it displaced back when the
// test ends.
func patchRoomFixture(t *testing.T, rooms ...lab.LabRoom) (http.Handler, *lab.LayoutRepository) {
	t.Helper()
	pool := labRunsPool(t)
	ctx := context.Background()
	today := time.Now().UTC().Format("2006-01-02")

	var prior json.RawMessage
	var priorCreated time.Time
	err := pool.QueryRow(ctx, `DELETE FROM lab_layouts WHERE difficulty = 'Normal' AND date = $1 RETURNING layout, created_at`, today).
		Scan(&prior, &priorCreated)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `DELETE FROM lab_layouts WHERE difficulty = 'Normal' AND date = $1`, today); err != nil {
			t.Error(err)
		}
		if prior == nil {
			return
		}
		if _, err := pool.Exec(ctx, `INSERT INTO lab_layouts (difficulty, date, layout, created_at) VALUES ('Normal', $1, $2, $3)`,
			today, prior, priorCreated); err != nil {
			t.Errorf("restore today's Normal layout: %v", err)
		}
	})

	room := func(id string, exits map[string]string) lab.LabRoom {
		return lab.LabRoom{ID: id, Name: "Basilica Atrium", Exits: exits, Contents: []string{}}
	}
	layout := lab.LabLayout{Difficulty: "Normal", Date: today, Rooms: []lab.LabRoom{
		room("7", map[string]string{"N": "9", "W": "8", "NW": "10", "C": "12"}),
		room("8", map[string]string{}), room("9", map[string]string{}), room("10", map[string]string{}),
		room("11", map[string]string{}), room("12", map[string]string{}),
	}}
	if len(rooms) > 0 {
		layout.Rooms = rooms
	}
	raw, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	repo := lab.NewLayoutRepository(pool)
	if _, err := repo.SaveLayout(ctx, "Normal", today, raw); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Patch("/api/lab/layout/{difficulty}/room/{roomId}", PatchRoom(repo, nil))
	return r, repo
}

func patchRoom(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/api/lab/layout/normal/room/7", bytes.NewReader([]byte(body))))
	return w
}

func storedExits(t *testing.T, repo *lab.LayoutRepository) map[string]string {
	t.Helper()
	raw, err := repo.GetLayout(context.Background(), "Normal", time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	var layout lab.LabLayout
	if err := json.Unmarshal(raw, &layout); err != nil {
		t.Fatal(err)
	}
	for _, r := range layout.Rooms {
		if r.ID == "7" {
			return r.Exits
		}
	}
	t.Fatal("room 7 missing from the stored layout")
	return nil
}

func TestPatchRoom_keep_happy_persists_a_relabelled_trial_exit(t *testing.T) {
	h, repo := patchRoomFixture(t)
	if w := patchRoom(t, h, `{"exits":{"N":"9","W":"8","SE":"10"}}`); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	want := map[string]string{"N": "9", "W": "8", "SE": "10", "C": "12"}
	if got := storedExits(t, repo); !maps.Equal(got, want) {
		t.Fatalf("stored exits = %v, want %v", got, want)
	}
}

func TestPatchRoom_keep_regression_persists_reciprocal_secret_passage(t *testing.T) {
	// Rebuilt from the reported log; golden-key and golden-door placement is inferred.
	h, repo := patchRoomFixture(t,
		lab.LabRoom{ID: "5", Name: "Aspirant's Trial", Exits: map[string]string{"NE": "6"}},
		lab.LabRoom{ID: "6", Name: "Sepulchre Atrium", Contents: []string{"golden-door"}, Exits: map[string]string{"NW": "8", "NE": "9"}},
		lab.LabRoom{ID: "8", Name: "Basilica Annex", Contents: []string{"golden-key"}},
		lab.LabRoom{ID: "9", Name: "Mansion Passage", Exits: map[string]string{"NE": "10"}},
		lab.LabRoom{ID: "10", Name: "Aspirant's Trial", Exits: map[string]string{}},
	)
	for _, patch := range []struct{ id, body string }{
		{"9", `{"secret_passage":"Well"}`},
		{"8", `{"secret_passage":"Fountain"}`},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/api/lab/layout/normal/room/"+patch.id, bytes.NewReader([]byte(patch.body))))
		if w.Code != http.StatusOK {
			t.Fatalf("room %s PATCH status %d: %s", patch.id, w.Code, w.Body)
		}
	}
	raw, err := repo.GetLayout(context.Background(), "Normal", time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	var stored lab.LabLayout
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"5": {"NE": "6"}, "6": {"NW": "8", "NE": "9"},
		"8": {"C": "9"}, "9": {"NE": "10", "C": "8"}, "10": {},
	}
	if len(stored.Rooms) != len(want) {
		t.Fatalf("stored %d rooms, want %d", len(stored.Rooms), len(want))
	}
	for _, room := range stored.Rooms {
		exits, ok := want[room.ID]
		if !ok || !maps.Equal(room.Exits, exits) {
			t.Errorf("stored room %s exits = %v, want %v", room.ID, room.Exits, exits)
		}
		if name := map[string]string{"9": "Well", "8": "Fountain"}[room.ID]; room.SecretPassage != name {
			t.Errorf("stored room %s mark = %q, want %q", room.ID, room.SecretPassage, name)
		}
	}
}

// keep:critical — a rejected relabel must leave the shared layout untouched;
// otherwise a bad edit reroutes every user of today's lab.
func TestPatchRoom_keep_critical_a_rejected_relabel_leaves_the_stored_layout_unchanged(t *testing.T) {
	h, repo := patchRoomFixture(t)
	if w := patchRoom(t, h, `{"exits":{"N":"9","W":"8","NW":"11"}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", w.Code, w.Body)
	}
	want := map[string]string{"N": "9", "W": "8", "NW": "10", "C": "12"}
	if got := storedExits(t, repo); !maps.Equal(got, want) {
		t.Fatalf("stored exits = %v, want unchanged %v", got, want)
	}
}
