//go:build integration

package handlers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/bossloot"
	"profitofexile/internal/device"
	"profitofexile/internal/league"
	"profitofexile/internal/retention"
	"profitofexile/internal/server"
	"profitofexile/internal/server/handlers"
)

type linkFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	router  http.Handler
	scope   league.Scope
	boss    string
	now     time.Time
	devices []string
	owners  []int64
}

func newLinkFixture(t *testing.T, tracer pgx.QueryTracer) *linkFixture {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL required")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal("invalid integration database configuration")
	}
	cfg.ConnConfig.Tracer = tracer
	cfg.MaxConns = max(cfg.MaxConns, 2)
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	scope, err := league.Resolve(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	f := &linkFixture{t: t, pool: pool, scope: scope, now: now, boss: fmt.Sprintf("synthetic-link-%d", now.UnixNano())}
	f.router = server.NewRouter(pool, nil, server.RouterConfig{
		Pool: pool, DeviceRepo: device.NewRepository(pool), League: scope,
		BossLoot: handlers.NewBossLoot(bossloot.NewRepository(pool), scope, nil),
	})
	t.Cleanup(func() {
		rows, err := pool.Query(ctx, `SELECT DISTINCT owner_id FROM devices
			WHERE fingerprint = ANY($1) AND owner_id IS NOT NULL`, f.devices)
		if err == nil {
			var linkedOwners []int64
			linkedOwners, err = pgx.CollectRows(rows, pgx.RowTo[int64])
			f.owners = append(f.owners, linkedOwners...)
		}
		if err != nil {
			t.Error(err)
		}
		for _, cleanup := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM boss_loot_runs WHERE boss = $1`, f.boss},
			{`DELETE FROM lab_runs WHERE device_id = ANY($1)`, f.devices},
			{`DELETE FROM devices WHERE fingerprint = ANY($1)`, f.devices},
			{`DELETE FROM owners WHERE id = ANY($1)`, f.owners},
		} {
			if _, err := pool.Exec(ctx, cleanup.sql, cleanup.arg); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func (f *linkFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) row(sql string, args ...any) pgx.Row {
	return f.pool.QueryRow(context.Background(), sql, args...)
}

func (f *linkFixture) addDevice(alias string) string {
	f.t.Helper()
	fp := fmt.Sprintf("%x", sha256.Sum256([]byte(f.boss+alias)))
	firstSeen := f.now.Add(time.Duration(len(f.devices)-60) * time.Minute)
	f.devices = append(f.devices, fp)
	f.exec(`INSERT INTO devices (fingerprint, alias, first_seen, last_seen) VALUES ($1, $2, $3, $4)`,
		fp, alias, firstSeen, f.now)
	return fp
}

func (f *linkFixture) group(devices ...string) int64 {
	f.t.Helper()
	var owner int64
	if err := f.row(`INSERT INTO owners DEFAULT VALUES RETURNING id`).Scan(&owner); err != nil {
		f.t.Fatal(err)
	}
	f.owners = append(f.owners, owner)
	f.exec(`UPDATE devices SET owner_id = $1 WHERE fingerprint = ANY($2)`, owner, devices)
	return owner
}

func (f *linkFixture) addRun(fp, profile string, number, order int, seed string) int64 {
	f.t.Helper()
	var id int64
	err := f.row(`INSERT INTO boss_loot_runs (league, device_id, boss, profile_key, profile_version, run_number, date, seed, items)
		VALUES ($1, $2, $3, $4, 1, $5, $6, $7, '{"quantities":{},"counted":[]}') RETURNING id`,
		f.scope.ID(), fp, f.boss, profile, number, f.now.Add(time.Duration(order-10)*time.Minute), seed).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *linkFixture) serve(ctx context.Context, method, path, fp string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("X-Device-ID", fp)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *linkFixture) issue(fp string) string {
	f.t.Helper()
	w := f.serve(context.Background(), http.MethodPost, "/api/device/link-code", fp, nil)
	var issued struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	linkResponse(f.t, w, http.StatusOK, &issued)
	if !regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`).MatchString(issued.Code) ||
		!issued.ExpiresAt.After(time.Now()) || issued.ExpiresAt.After(time.Now().Add(10*time.Minute)) {
		f.t.Fatal("issued code must use Crockford groups of four and expire within ten minutes")
	}
	return issued.Code
}

func linkBody(code string, apply bool) []byte {
	return fmt.Appendf(nil, `{"code":%q,"apply":%t}`, code, apply)
}

func linkResponse(t *testing.T, w *httptest.ResponseRecorder, status int, out any) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d, response: %s", w.Code, status, w.Body)
	}
	decoder := json.NewDecoder(w.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		t.Fatalf("decode link response: %v", err)
	}
}

func hasLinkError(w *httptest.ResponseRecorder, want string) bool {
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) != nil {
		return false
	}
	if body.Code != "" {
		return body.Code == want
	}
	return body.Error == want
}

type linkMember struct {
	Alias      string `json:"alias"`
	ThisDevice *bool  `json:"this_device"`
}

func assertLinkMembers(t *testing.T, members []linkMember, caller string, aliases ...string) {
	t.Helper()
	if len(members) != len(aliases) {
		t.Fatalf("members = %v, want aliases %v", members, aliases)
	}
	for i, alias := range aliases {
		member := members[i]
		if member.Alias != alias || member.ThisDevice == nil || *member.ThisDevice != (alias == caller) {
			t.Fatalf("member %d = %+v, want alias %q and this_device=%t", i, member, alias, alias == caller)
		}
	}
}

type linkCounts struct {
	BossLoot   int `json:"boss_loot"`
	Lab        int `json:"lab"`
	Renumbered int `json:"renumbered"`
}

type linkResult struct {
	Linked     *bool        `json:"linked"`
	Devices    []linkMember `json:"devices"`
	Runs       linkCounts   `json:"runs"`
	Duplicates []struct {
		Boss       string  `json:"boss"`
		ProfileKey string  `json:"profile_key"`
		RunNumbers []int64 `json:"run_numbers"`
	} `json:"duplicates"`
}

func (f *linkFixture) assertLink(code string, joining string, apply bool, wantError string, status int) {
	f.t.Helper()
	w := f.serve(context.Background(), http.MethodPost, "/api/device/link", joining, linkBody(code, apply))
	if w.Code != status || !hasLinkError(w, wantError) {
		f.t.Fatalf("apply=%t: status = %d, response = %s; want %d %s", apply, w.Code, w.Body, status, wantError)
	}
}

func (f *linkFixture) snapshot() [3]string {
	f.t.Helper()
	var state [3]string
	err := f.row(`SELECT
		(SELECT COALESCE(jsonb_object_agg(fingerprint, owner_id), '{}')::text FROM devices WHERE fingerprint = ANY($1)),
		(SELECT COALESCE(jsonb_agg(to_jsonb(r) ORDER BY id), '[]')::text FROM boss_loot_runs AS r WHERE boss = $2),
		(SELECT COALESCE(jsonb_agg(to_jsonb(c) ORDER BY device_fingerprint), '[]')::text FROM device_link_codes AS c WHERE device_fingerprint = ANY($1))`,
		f.devices, f.boss).Scan(&state[0], &state[1], &state[2])
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

func (f *linkFixture) assertUnchanged(before [3]string) {
	f.t.Helper()
	after := f.snapshot()
	for i, name := range []string{"memberships", "runs", "codes"} {
		if before[i] != after[i] {
			f.t.Errorf("%s changed across a read or a rejected link", name)
		}
	}
}

func (f *linkFixture) assertOwner(want int64, devices ...string) {
	f.t.Helper()
	var owners, members int
	var owner *int64
	err := f.row(`SELECT count(DISTINCT owner_id), count(owner_id), min(owner_id)
		FROM devices WHERE fingerprint = ANY($1)`, devices).Scan(&owners, &members, &owner)
	if err != nil || owners != 1 || members != len(devices) || owner == nil || (want != 0 && *owner != want) {
		f.t.Fatalf("expected %d devices in one owner (requested ID %d); owners=%d members=%d owner=%v err=%v",
			len(devices), want, owners, members, owner, err)
	}
}

func (f *linkFixture) assertSequence(profile string, ids ...int64) {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT id, run_number FROM boss_loot_runs
		WHERE boss = $1 AND profile_key = $2 ORDER BY run_number, id`, f.boss, profile)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var actual []int64
	for rows.Next() {
		var id, number int64
		if err := rows.Scan(&id, &number); err != nil {
			f.t.Fatal(err)
		}
		actual = append(actual, id)
		if number != int64(len(actual)) {
			f.t.Errorf("%s: row %d has run number %d, want %d", profile, id, number, len(actual))
		}
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	if !slices.Equal(actual, ids) {
		f.t.Errorf("%s: run IDs in number order %v, want %v", profile, actual, ids)
	}
}

func TestKeepHappyDeviceLinkPreviewAndApply(t *testing.T) {
	f := newLinkFixture(t, nil)
	a, b := f.addDevice("Synthetic A"), f.addDevice("Synthetic B")
	const profile = "Normal"
	a1 := f.addRun(a, profile, 1, 1, "shared")
	b1 := f.addRun(b, profile, 1, 2, "shared")
	a2 := f.addRun(a, profile, 2, 3, "a2")
	b2 := f.addRun(b, profile, 2, 4, "b2")
	a3 := f.addRun(a, profile, 3, 5, "a3")
	f.exec(`INSERT INTO lab_runs (device_id, difficulty, strategy, started_at, elapsed_seconds, room_count)
		VALUES ($1, 'Uber', 'fast', $3, 300, 1), ($2, 'Uber', 'fast', $3, 300, 1)`, a, b, f.now)
	code := f.issue(a)
	before := f.snapshot()
	assertGroup := func(caller, alias string, aliases ...string) {
		t.Helper()
		var group struct {
			Devices []linkMember `json:"devices"`
		}
		linkResponse(t, f.serve(context.Background(), http.MethodGet, "/api/device/group", caller, nil), http.StatusOK, &group)
		assertLinkMembers(t, group.Devices, alias, aliases...)
	}
	assertGroup(b, "Synthetic B", "Synthetic B")

	for _, apply := range []bool{false, true} {
		var result linkResult
		w := f.serve(context.Background(), http.MethodPost, "/api/device/link", b, linkBody(code, apply))
		linkResponse(t, w, http.StatusOK, &result)
		assertLinkMembers(t, result.Devices, "Synthetic B", "Synthetic A", "Synthetic B")
		if result.Linked == nil || *result.Linked != apply || result.Runs != (linkCounts{BossLoot: 5, Lab: 2, Renumbered: 5}) {
			t.Errorf("apply=%t: linked=%v, runs=%+v; want linked=%t and 5 boss, 2 lab, 5 renumbered", apply, result.Linked, result.Runs, apply)
		}
		if len(result.Duplicates) != 1 || result.Duplicates[0].Boss != f.boss ||
			result.Duplicates[0].ProfileKey != profile || !slices.Equal(result.Duplicates[0].RunNumbers, []int64{1, 2}) {
			t.Errorf("apply=%t: duplicates=%+v, want %s/%s runs 1 and 2", apply, result.Duplicates, f.boss, profile)
		}
		if !apply {
			f.assertUnchanged(before)
		}
	}
	f.assertOwner(0, a, b)
	f.assertSequence(profile, a1, b1, a2, b2, a3)
	var remaining int
	if err := f.row(`SELECT count(*) FROM device_link_codes WHERE device_fingerprint = $1`, a).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("apply should consume the code: rows=%d err=%v", remaining, err)
	}
	f.assertLink(code, b, true, "code_invalid", http.StatusNotFound)
	assertGroup(b, "Synthetic B", "Synthetic A", "Synthetic B")

	submit := bossloot.Submit{
		Profile: bossloot.Profile{Boss: f.boss, ProfileKey: profile, ProfileVersion: 1},
		Mode:    "forceNew",
		Items:   bossloot.Items{Quantities: map[string]int64{}, Counted: []string{}},
	}
	body, err := json.Marshal(submit)
	if err != nil {
		t.Fatal(err)
	}
	var result bossloot.SubmitOutcome
	linkResponse(t, f.serve(context.Background(), http.MethodPost, "/api/boss-loot/runs", b, body), http.StatusCreated, &result)
	if result.State != "saved" || result.Run.Run != 6 {
		t.Fatalf("next submission outcome = %+v, want saved run 6", result)
	}
}

// Admitting a joiner from another owner would move and renumber its group's data.
func TestKeepCriticalDeviceLinkRefusesAnotherOwner(t *testing.T) {
	for _, name := range []string{"grouped issuer", "unlinked issuer"} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t, nil)
			a, c, peer := f.addDevice("Synthetic A"), f.addDevice("Synthetic C"), f.addDevice("Synthetic peer")
			if name == "grouped issuer" {
				f.group(a, f.addDevice("Synthetic issuer peer"))
			}
			f.group(c, peer)
			f.addRun(a, "Normal", 1, 1, "a1")
			f.addRun(c, "Normal", 1, 2, "c1")
			f.addRun(peer, "Normal", 2, 3, "p1")
			code := f.issue(a)
			before := f.snapshot()
			f.assertLink(code, c, true, "already_linked", http.StatusConflict)
			f.assertUnchanged(before)
		})
	}
}

type linkApplyKey struct{}

type linkApplyTracer struct {
	mu       sync.Mutex
	consumes [2]int
	started  chan struct{}
}

func (tr *linkApplyTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	i, tagged := ctx.Value(linkApplyKey{}).(int)
	sql := strings.ToLower(strings.Join(strings.Fields(data.SQL), " "))
	if !tagged || !strings.HasPrefix(sql, "delete from device_link_codes ") || !strings.Contains(sql, "returning device_fingerprint") {
		return ctx
	}
	tr.mu.Lock()
	tr.consumes[i]++
	if tr.consumes == [2]int{1, 1} {
		close(tr.started)
	}
	tr.mu.Unlock()
	// Both requests enter their transactions before either consumes a code.
	select {
	case <-tr.started:
	case <-ctx.Done():
	}
	return ctx
}

func (tr *linkApplyTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// A race can silently leave a member's runs outside the shared sequence.
func TestKeepCriticalDeviceLinkConcurrentJoins(t *testing.T) {
	tracer := &linkApplyTracer{started: make(chan struct{})}
	f := newLinkFixture(t, tracer)
	a, d := f.addDevice("Synthetic A"), f.addDevice("Synthetic D")
	b, c := f.addDevice("Synthetic B"), f.addDevice("Synthetic C")
	owner := f.group(a, d)
	normal := []int64{
		f.addRun(a, "Normal", 1, 1, "a1"), f.addRun(d, "Normal", 2, 2, "d1"),
		f.addRun(b, "Normal", 1, 3, "b1"), f.addRun(c, "Normal", 1, 4, "c1"),
	}
	hard := []int64{f.addRun(d, "Hard", 1, 1, "d2"), f.addRun(c, "Hard", 1, 2, "c2")}
	codes := [2]string{f.issue(a), f.issue(d)}
	var responses [2]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i, joining := range []string{b, c} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.WithValue(context.Background(), linkApplyKey{}, i)
			responses[i] = f.serve(ctx, http.MethodPost, "/api/device/link", joining, linkBody(codes[i], true))
		}()
	}
	wg.Wait()
	for i, w := range responses {
		var result linkResult
		linkResponse(t, w, http.StatusOK, &result)
		if result.Linked == nil || !*result.Linked || tracer.consumes[i] != 1 {
			t.Errorf("apply %d: linked=%v, code DELETE attempts=%d, want linked with exactly one attempt", i, result.Linked, tracer.consumes[i])
		}
	}
	f.assertOwner(owner, a, b, c, d)
	f.assertSequence("Normal", normal...)
	f.assertSequence("Hard", hard...)
}

// Accepting an expired code or an ineligible issuer can irreversibly link devices.
func TestKeepCriticalDeviceLinkInvalidCode(t *testing.T) {
	for _, name := range []string{"expired code", "banned issuer", "inactive issuer"} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t, nil)
			a, b := f.addDevice("Synthetic A"), f.addDevice("Synthetic B")
			f.addRun(a, "Normal", 1, 1, "a1")
			f.addRun(b, "Normal", 1, 2, "b1")
			code := f.issue(a)
			switch name {
			case "expired code":
				f.exec(`UPDATE device_link_codes SET expires_at = now() - interval '1 minute' WHERE device_fingerprint = $1`, a)
			case "banned issuer":
				f.exec(`UPDATE devices SET banned = TRUE WHERE fingerprint = $1`, a)
			case "inactive issuer":
				cutoff := retention.NewPurger(f.pool).Cutoff()
				f.exec(`UPDATE devices SET last_seen = $2 WHERE fingerprint = $1`, a, cutoff.Add(-time.Hour))
			}
			before := f.snapshot()
			for _, apply := range []bool{false, true} {
				f.assertLink(code, b, apply, "code_invalid", http.StatusNotFound)
				f.assertUnchanged(before)
			}
		})
	}
}

// A missing global budget would silently remove the shared guessing defence.
func TestKeepCriticalDeviceLinkGlobalLimit(t *testing.T) {
	f := newLinkFixture(t, nil)
	issuer := f.addDevice("Synthetic issuer")
	code := f.issue(issuer)
	unissued := "0000-0000"
	if code == unissued {
		unissued = "0000-0001"
	}
	workers := make([]string, 40)
	for i := range workers {
		workers[i] = f.addDevice(fmt.Sprintf("Synthetic worker %d", i))
	}
	probes := make([]string, 8)
	for i := range probes {
		probes[i] = f.addDevice(fmt.Sprintf("Synthetic probe %d", i))
	}
	control := f.addDevice("Synthetic control")
	before := f.snapshot()
	var baseline linkResult
	linkResponse(t, f.serve(context.Background(), http.MethodPost, "/api/device/link", control, linkBody(code, false)), http.StatusOK, &baseline)
	assertLinkMembers(t, baseline.Devices, "Synthetic control", "Synthetic issuer", "Synthetic control")

	burst := func(requests int, probe bool) (blocked, unexpected int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		start := make(chan struct{})
		for i, worker := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for j := range requests {
					body := linkBody(unissued, (i+j)%2 == 0)
					w := f.serve(context.Background(), http.MethodPost, "/api/device/link", worker, body)
					if w.Code != http.StatusTooManyRequests && (w.Code != http.StatusNotFound || !hasLinkError(w, "code_invalid")) {
						mu.Lock()
						unexpected++
						mu.Unlock()
					}
				}
			}()
		}
		if probe {
			for _, joining := range probes {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					w := f.serve(context.Background(), http.MethodPost, "/api/device/link", joining, linkBody(code, false))
					switch w.Code {
					case http.StatusTooManyRequests:
						wait, err := strconv.Atoi(w.Header().Get("Retry-After"))
						mu.Lock()
						if err == nil && wait > 0 {
							blocked++
						} else {
							unexpected++
						}
						mu.Unlock()
					case http.StatusOK:
						var response linkResult
						if json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Linked == nil || *response.Linked || len(response.Devices) != 2 {
							mu.Lock()
							unexpected++
							mu.Unlock()
						}
					default:
						mu.Lock()
						unexpected++
						mu.Unlock()
					}
				}()
			}
		}
		close(start)
		wg.Wait()
		return blocked, unexpected
	}
	if _, unexpected := burst(8, false); unexpected != 0 {
		t.Fatalf("global budget setup returned %d unexpected responses", unexpected)
	}
	blocked, unexpected := burst(1, true)
	if blocked == 0 || unexpected != 0 {
		t.Errorf("valid code probes blocked with Retry-After = %d, unexpected responses = %d; want at least one blocked and zero unexpected", blocked, unexpected)
	}
	f.assertUnchanged(before)
}
