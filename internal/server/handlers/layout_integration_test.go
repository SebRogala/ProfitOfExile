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
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/lab"
)

// patchRoomFixture stores today's Normal layout holding the 2026-11-29 Uber
// room 7 shape (exits N>9, W>8, NW>10, secret passage to 12) and returns a
// router serving PatchRoom against it. PatchRoom only edits today's row, so the
// fixture takes that row's place and puts any row it displaced back when the
// test ends. It also returns the pool so a test can hold the row lock itself.
func patchRoomFixture(t *testing.T, rooms ...lab.LabRoom) (http.Handler, *lab.LayoutRepository, *pgxpool.Pool) {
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
	return r, repo, pool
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
	h, repo, _ := patchRoomFixture(t)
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
	h, repo, _ := patchRoomFixture(t,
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
	h, repo, _ := patchRoomFixture(t)
	if w := patchRoom(t, h, `{"exits":{"N":"9","W":"8","NW":"11"}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", w.Code, w.Body)
	}
	want := map[string]string{"N": "9", "W": "8", "NW": "10", "C": "12"}
	if got := storedExits(t, repo); !maps.Equal(got, want) {
		t.Fatalf("stored exits = %v, want unchanged %v", got, want)
	}
}

func patchRoomAt(ctx context.Context, h http.Handler, roomID, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/lab/layout/normal/room/"+roomID, bytes.NewReader([]byte(body))).WithContext(ctx)
	h.ServeHTTP(w, req)
	return w
}

func storedAreaCodes(t *testing.T, repo *lab.LayoutRepository) map[string]string {
	t.Helper()
	raw, err := repo.GetLayout(context.Background(), "Normal", time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	var layout lab.LabLayout
	if err := json.Unmarshal(raw, &layout); err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, r := range layout.Rooms {
		codes[r.ID] = r.AreaCode
	}
	return codes
}

// keep:regression, also keep:critical — two editors saving different rooms of
// the same layout at once must both persist; a lost edit answers 200 OK
// silently and the shared layout keeps the stale room.
func TestPatchRoom_keep_regression_concurrent_patches_on_different_rooms_both_persist(t *testing.T) {
	h, repo, pool := patchRoomFixture(t)
	today := time.Now().UTC().Format("2006-01-02")

	lockCtx, lockCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer lockCancel()
	lockTx, err := pool.Begin(lockCtx)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() error {
		if released {
			return nil
		}
		released = true
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return lockTx.Rollback(ctx)
	}
	var held json.RawMessage
	if err := lockTx.QueryRow(lockCtx, `SELECT layout FROM lab_layouts WHERE difficulty = 'Normal' AND date = $1 FOR UPDATE`, today).Scan(&held); err != nil {
		if rbErr := release(); rbErr != nil {
			t.Errorf("roll back the lock-holding transaction: %v", rbErr)
		}
		t.Fatal(err)
	}

	reqCtx, reqCancel := context.WithTimeout(context.Background(), 20*time.Second)
	var wg sync.WaitGroup
	edits := map[string]string{"8": "c_branch", "9": "dg_quad"}
	results := map[string]*httptest.ResponseRecorder{}
	var mu sync.Mutex
	for id, code := range edits {
		wg.Add(1)
		go func(id, code string) {
			defer wg.Done()
			w := patchRoomAt(reqCtx, h, id, `{"areacode":"`+code+`"}`)
			mu.Lock()
			results[id] = w
			mu.Unlock()
		}(id, code)
	}
	patchesDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(patchesDone)
	}()
	patchesFinished := func(timeout time.Duration) bool {
		select {
		case <-patchesDone:
			return true
		case <-time.After(timeout):
			return false
		}
	}
	// Runs before the fixture's cleanup (LIFO), so a failure never leaves the
	// row locked under the fixture's DELETE.
	t.Cleanup(func() {
		reqCancel()
		if err := release(); err != nil {
			t.Errorf("cleanup: roll back the lock-holding transaction: %v", err)
		}
		if !patchesFinished(10 * time.Second) {
			t.Error("cleanup: the concurrent PATCHes did not return within 10s of cancel and release")
		}
	})

	deadline := time.Now().Add(10 * time.Second)
	pollCtx, pollCancel := context.WithDeadline(context.Background(), deadline)
	defer pollCancel()
	for waiting := 0; ; {
		err := pool.QueryRow(pollCtx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query ILIKE '%lab_layouts%'`).Scan(&waiting)
		if err != nil && pollCtx.Err() == nil {
			t.Fatal(err)
		}
		if err == nil && waiting >= 2 {
			break
		}
		if pollCtx.Err() != nil || time.Now().After(deadline) {
			t.Fatalf("timed out waiting for both PATCHes to block on the held layout row lock (%d waiting)", waiting)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := release(); err != nil {
		t.Fatalf("roll back the lock-holding transaction to release the row: %v", err)
	}
	if !patchesFinished(15 * time.Second) {
		t.Fatal("timed out waiting 15s for both PATCHes to return after the row lock was released")
	}

	for id := range edits {
		if w := results[id]; w == nil || w.Code != http.StatusOK {
			t.Fatalf("room %s PATCH: %+v", id, w)
		}
	}
	got := storedAreaCodes(t, repo)
	for id, code := range edits {
		if got[id] != code {
			t.Errorf("stored room %s areacode = %q, want %q (a concurrent edit was lost)", id, got[id], code)
		}
	}
}

// keep:critical — a PATCH rejected by whole-layout validation must leave the
// stored layout byte-identical and release the row, otherwise a bad edit
// corrupts today's shared lab or blocks every later edit.
func TestPatchRoom_keep_critical_a_rejected_validation_rolls_back_and_releases_the_layout(t *testing.T) {
	h, repo, _ := patchRoomFixture(t)
	today := time.Now().UTC().Format("2006-01-02")
	before, err := repo.GetLayout(context.Background(), "Normal", today)
	if err != nil {
		t.Fatal(err)
	}

	w := patchRoom(t, h, `{"areacode":"not_a_room"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", w.Code, w.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	if want := `room[0]: invalid area code "not_a_room"`; body["error"] != want {
		t.Fatalf("error = %q, want %q", body["error"], want)
	}
	after, err := repo.GetLayout(context.Background(), "Normal", today)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("stored layout changed after a rejected PATCH:\nbefore %s\nafter  %s", before, after)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if w := patchRoomAt(ctx, h, "7", `{"areacode":"c_quad"}`); w.Code != http.StatusOK {
		t.Fatalf("follow-up PATCH status %d: %s", w.Code, w.Body)
	}
	if got := storedAreaCodes(t, repo)["7"]; got != "c_quad" {
		t.Fatalf("stored room 7 areacode = %q, want c_quad", got)
	}
}
