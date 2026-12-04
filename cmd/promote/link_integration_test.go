//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/bossloot"
	"profitofexile/internal/league"
)

const linkTestLeague = "Mirage"
const linkTestProfile = "Normal"

type linkFixture struct {
	pool          *pgxpool.Pool
	dsn           *url.URL
	devices       []string
	initialOwners []int64
	createdOwners []int64
}

func newLinkFixture(t *testing.T, count int) *linkFixture {
	t.Helper()
	dsn, err := url.Parse(os.Getenv("DATABASE_URL"))
	if err != nil || !regexp.MustCompile(`^/profitofexile(_[a-z0-9]+)?_integration$`).MatchString(dsn.Path) {
		t.Fatal("DATABASE_URL must select a ProfitOfExile integration database")
	}
	pool, err := pgxpool.New(context.Background(), dsn.String())
	if err != nil {
		t.Fatal("could not configure the integration database connection")
	}
	t.Cleanup(pool.Close)
	f := &linkFixture{pool: pool, dsn: dsn}
	f.initialOwners = f.ownerIDs(t)
	t.Cleanup(func() {
		for _, cleanup := range []struct {
			query string
			args  []any
		}{
			{`DELETE FROM boss_loot_runs WHERE device_id = ANY($1)`, []any{f.devices}},
			{`DELETE FROM owners WHERE id <> ALL(COALESCE($1::bigint[], '{}')) AND (
				id = ANY($2::bigint[]) OR id IN (SELECT owner_id FROM devices WHERE fingerprint = ANY($3))
			)`, []any{f.initialOwners, f.createdOwners, f.devices}},
			{`DELETE FROM devices WHERE fingerprint = ANY($1)`, []any{f.devices}},
		} {
			if _, err := pool.Exec(context.Background(), cleanup.query, cleanup.args...); err != nil {
				t.Errorf("clean up link fixture: %v", err)
			}
		}
	})
	for range count {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			t.Fatal(err)
		}
		fingerprint := fmt.Sprintf("%x", random)
		f.exec(t, `INSERT INTO devices(fingerprint) VALUES ($1)`, fingerprint)
		f.devices = append(f.devices, fingerprint)
	}
	return f
}

func (f *linkFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *linkFixture) createOwner(t *testing.T, devices ...string) int64 {
	t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), `INSERT INTO owners DEFAULT VALUES RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.createdOwners = append(f.createdOwners, id)
	f.exec(t, `UPDATE devices SET owner_id=$1 WHERE fingerprint = ANY($2)`, id, devices)
	return id
}

func (f *linkFixture) seedRun(t *testing.T, device, profile string, number, day int, seed string) {
	t.Helper()
	f.exec(t, `INSERT INTO boss_loot_runs(league, device_id, boss, profile_key, profile_version, run_number, date, seed, items)
		VALUES ($1, $2, 'catarina', $3, 1, $4, $5, $6, '{"quantities":{},"counted":[]}')`,
		linkTestLeague, device, profile, number, time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC), seed)
}

func (f *linkFixture) connectionURL(application string) string {
	dsn := *f.dsn
	query := dsn.Query()
	query.Set("application_name", application)
	dsn.RawQuery = query.Encode()
	return dsn.String()
}

func (f *linkFixture) link(ctx context.Context, application string, apply bool, devices ...string) (string, error) {
	args := []string{"run", "./cmd/promote", "link"}
	if apply {
		args = append(args, "--apply")
	}
	for _, dev := range devices {
		args = append(args, dev[:8])
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = "../.."
	dsn := f.connectionURL(application)
	cmd.Env = append(cmd.Environ(), "DATABASE_URL="+dsn)
	output, err := cmd.CombinedOutput()
	return strings.ReplaceAll(string(output), dsn, "[database URL]"), err
}

func (f *linkFixture) submit(ctx context.Context, application, device, seed string) (bossloot.Run, error) {
	pool, err := pgxpool.New(ctx, f.connectionURL(application))
	if err != nil {
		return bossloot.Run{}, fmt.Errorf("could not configure the submit connection")
	}
	defer pool.Close()
	out, err := bossloot.NewRepository(pool).Submit(ctx, league.Historical(linkTestLeague), device, bossloot.Submit{
		Profile: bossloot.Profile{Boss: "catarina", ProfileKey: linkTestProfile, ProfileVersion: 1},
		Mode:    "new",
		Seed:    &seed,
		Items:   bossloot.Items{Quantities: map[string]int64{}, Counted: []string{}},
	})
	return out.Run, err
}

type linkState struct {
	owners       []int64
	deviceOwners []int64
	runNumbers   []int64
	sequence     int64
	called       bool
}

func (f *linkFixture) ownerIDs(t *testing.T) []int64 {
	t.Helper()
	var owners []int64
	if err := f.pool.QueryRow(context.Background(),
		`SELECT ARRAY(SELECT id FROM owners ORDER BY id)`).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	return owners
}

func (f *linkFixture) state(t *testing.T) linkState {
	t.Helper()
	state := linkState{owners: f.ownerIDs(t)}
	err := f.pool.QueryRow(context.Background(), `SELECT
		ARRAY(SELECT COALESCE(d.owner_id, 0) FROM unnest($1::text[]) WITH ORDINALITY AS input(fingerprint, pos)
			JOIN devices d USING (fingerprint) ORDER BY input.pos),
		ARRAY(SELECT run_number FROM boss_loot_runs WHERE device_id = ANY($1) ORDER BY id),
		last_value, is_called FROM owners_id_seq`, f.devices).
		Scan(&state.deviceOwners, &state.runNumbers, &state.sequence, &state.called)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

type linkMapping struct {
	device, profile string
	old, new        int
}

func requireLinkMappings(t *testing.T, output string, mappings []linkMapping) {
	t.Helper()
	var rows []string
	arrow := regexp.MustCompile(`\d+\s*(?:→|->)\s*\d+`)
	for _, line := range strings.Split(output, "\n") {
		if arrow.MatchString(line) {
			rows = append(rows, strings.TrimSpace(line))
		}
	}
	if len(rows) != len(mappings) {
		t.Fatalf("mapping lines = %d, want %d:\n%s", len(rows), len(mappings), output)
	}
	for i, m := range mappings {
		pattern := fmt.Sprintf(`^%s\b.*\b%s\b.*\b%d\s*(?:→|->)\s*%d\b`,
			m.device[:8], regexp.QuoteMeta(m.profile), m.old, m.new)
		if !regexp.MustCompile(pattern).MatchString(rows[i]) {
			t.Errorf("mapping line %d = %q, want %s %s %d → %d", i+1, rows[i], m.device[:8], m.profile, m.old, m.new)
		}
	}
	if !strings.Contains(rows[1], "same seed") {
		t.Errorf("Y's first run lacks the same-seed flag: %q", rows[1])
	}
}

func TestLinkPreviewThenApplyRenumbersByDate(t *testing.T) {
	t.Run("keep:happy", func(t *testing.T) {
		f := newLinkFixture(t, 2)
		x, y := f.devices[0], f.devices[1]
		f.seedRun(t, x, "Normal", 1, 1, "shared")
		f.seedRun(t, x, "Normal", 2, 3, "x2")
		f.seedRun(t, x, "Normal", 3, 5, "x3")
		f.seedRun(t, y, "Normal", 1, 2, "shared")
		f.seedRun(t, y, "Normal", 2, 4, "y2")
		f.seedRun(t, y, "Uber", 1, 1, "y1")
		f.seedRun(t, y, "Uber", 2, 2, "y2")
		f.seedRun(t, y, "Uber", 3, 3, "y3")
		f.seedRun(t, x, "Uber", 2, 4, "x2")
		f.seedRun(t, x, "Uber", 1, 5, "x1")
		mappings := []linkMapping{
			{x, "Normal", 1, 1}, {y, "Normal", 1, 2}, {x, "Normal", 2, 3},
			{y, "Normal", 2, 4}, {x, "Normal", 3, 5},
			{y, "Uber", 1, 1}, {y, "Uber", 2, 2}, {y, "Uber", 3, 3},
			{x, "Uber", 2, 4}, {x, "Uber", 1, 5},
		}
		before := f.state(t)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		output, err := f.link(ctx, "link-test-preview", false, x, y)
		if err != nil {
			t.Fatalf("promote link preview should succeed: %v\n%s", err, output)
		}
		requireLinkMappings(t, output, mappings)
		if got := f.state(t); !reflect.DeepEqual(got, before) {
			t.Fatalf("preview changed database state: got %+v, want %+v", got, before)
		}

		output, err = f.link(ctx, "link-test-apply", true, x, y)
		if err != nil {
			t.Fatalf("promote link --apply should succeed: %v\n%s", err, output)
		}
		requireLinkMappings(t, output, mappings)
		after := f.state(t)
		if len(after.deviceOwners) != 2 || after.deviceOwners[0] == 0 || after.deviceOwners[0] != after.deviceOwners[1] ||
			len(after.owners) != len(before.owners)+1 || !slices.Contains(after.owners, after.deviceOwners[0]) {
			t.Fatalf("apply should create one owner shared by both devices: before %+v, after %+v", before, after)
		}
		if want := []int64{1, 3, 5, 2, 4, 1, 2, 3, 4, 5}; !slices.Equal(after.runNumbers, want) {
			t.Fatalf("stored run numbers in insertion order = %v, want %v", after.runNumbers, want)
		}
		next, err := f.submit(ctx, "link-test-next", y, "next")
		if err != nil || next.Run != 6 {
			t.Fatalf("new run from Y after linking = %d, %v, want run 6", next.Run, err)
		}
	})
}

func TestLinkRefusesDevicesInTwoOwners(t *testing.T) {
	// keep:critical — accepting the link would irreversibly merge two owners' histories.
	t.Run("keep:critical", func(t *testing.T) {
		f := newLinkFixture(t, 2)
		x, y := f.devices[0], f.devices[1]
		f.createOwner(t, x)
		f.createOwner(t, y)
		f.seedRun(t, x, linkTestProfile, 1, 1, "x")
		f.seedRun(t, y, linkTestProfile, 1, 2, "y")
		before := f.state(t)
		conflict := regexp.MustCompile(`(?i)\b(?:owner conflict|(?:different|multiple|two|distinct|separate) owners|more than one owner)\b`)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		for _, apply := range []bool{false, true} {
			output, err := f.link(ctx, "link-test-conflict", apply, x, y)
			exit, exited := err.(*exec.ExitError)
			if !exited || exit.ExitCode() <= 0 || !conflict.MatchString(output) {
				t.Errorf("promote link (apply=%t) should exit non-zero with an owner conflict: %v\n%s", apply, err, output)
			}
			if got := f.state(t); !reflect.DeepEqual(got, before) {
				t.Fatalf("refusal (apply=%t) changed database state: got %+v, want %+v", apply, got, before)
			}
		}
	})
}

func (f *linkFixture) apply(touched string, devices ...string) func(context.Context, string) error {
	return func(ctx context.Context, application string) error {
		output, err := f.link(ctx, application, true, devices...)
		if err != nil {
			return fmt.Errorf("promote link --apply should succeed: %w\n%s", err, output)
		}
		if !strings.Contains(output, touched[:8]) {
			return fmt.Errorf("promote link --apply should map device %s:\n%s", touched[:8], output)
		}
		return nil
	}
}

func (f *linkFixture) runConcurrent(t *testing.T, lock string, args []any, workers ...func(context.Context, string) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer func() {
		cancel()
		_ = holder.Rollback(context.Background())
		wg.Wait()
	}()
	if _, err := holder.Exec(ctx, lock, args...); err != nil {
		t.Fatal(err)
	}

	names := make([]string, len(workers))
	results := make(chan error, len(workers))
	for i, worker := range workers {
		names[i] = fmt.Sprintf("link-test-%s-%d", f.devices[0][:8], i)
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			results <- worker(ctx, name)
		}(names[i])
	}

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		// Stats queries outside the lock holder's transaction see fresh worker state.
		err := f.pool.QueryRow(ctx, `SELECT count(DISTINCT application_name) FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = ANY($1)
			AND wait_event_type = 'Lock'`, names).Scan(&waiting)
		if err != nil {
			t.Fatalf("check overlap of link workers: %v", err)
		}
		if waiting == len(workers) {
			break
		}
		select {
		case result := <-results:
			t.Fatalf("worker finished before both operations overlapped: %v", result)
		case <-ctx.Done():
			t.Fatalf("waiting for both operations to overlap: %v", ctx.Err())
		case <-ticker.C:
		}
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatalf("release overlap lock: %v", err)
	}
	for range workers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func (f *linkFixture) requireLinkedSequence(t *testing.T, owner int64, numbers []int64) {
	t.Helper()
	state := f.state(t)
	if len(state.deviceOwners) != len(f.devices) {
		t.Fatalf("device owners = %v, want %d devices", state.deviceOwners, len(f.devices))
	}
	for _, got := range state.deviceOwners {
		if got != owner {
			t.Fatalf("device owners = %v, want all %d", state.deviceOwners, owner)
		}
	}
	slices.Sort(state.runNumbers)
	if !slices.Equal(state.runNumbers, numbers) {
		t.Fatalf("group run numbers = %v, want %v", state.runNumbers, numbers)
	}
}

func TestLinkApplyConcurrentWithSubmitKeepsNumbersUnique(t *testing.T) {
	// keep:critical — competing writes can silently duplicate a group number or lose B's run.
	t.Run("keep:critical", func(t *testing.T) {
		f := newLinkFixture(t, 3)
		a, b, c := f.devices[0], f.devices[1], f.devices[2]
		owner := f.createOwner(t, a, b)
		f.seedRun(t, a, linkTestProfile, 1, 1, "a")
		f.seedRun(t, b, linkTestProfile, 2, 3, "b")
		f.seedRun(t, c, linkTestProfile, 1, 2, "c")

		// SHARE allows both reads to start and holds writes until both operations are waiting.
		f.runConcurrent(t, `LOCK TABLE boss_loot_runs IN SHARE MODE`, nil, f.apply(c, a, c),
			func(ctx context.Context, application string) error {
				_, err := f.submit(ctx, application, b, "b-concurrent")
				return err
			})
		f.requireLinkedSequence(t, owner, []int64{1, 2, 3, 4})
		var submitted int
		if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM boss_loot_runs
			WHERE device_id=$1 AND seed='b-concurrent' AND run_number=4`, b).Scan(&submitted); err != nil {
			t.Fatal(err)
		}
		if submitted != 1 {
			t.Fatalf("B's concurrent submission at number 4 has %d stored rows, want 1", submitted)
		}
	})
}

func TestLinkTwoConcurrentLinksIntoOneOwner(t *testing.T) {
	// keep:critical — a lock-order deadlock aborts one link and leaves its history outside the group.
	t.Run("keep:critical", func(t *testing.T) {
		f := newLinkFixture(t, 4)
		a, b, c, d := f.devices[0], f.devices[1], f.devices[2], f.devices[3]
		owner := f.createOwner(t, a, b)
		f.seedRun(t, a, linkTestProfile, 1, 1, "a")
		f.seedRun(t, b, linkTestProfile, 2, 3, "b")
		f.seedRun(t, c, linkTestProfile, 1, 2, "c")
		f.seedRun(t, d, linkTestProfile, 1, 4, "d")

		// This lock allows FK key-share locks but holds both requests for an owner update lock.
		f.runConcurrent(t, `SELECT id FROM owners WHERE id=$1 FOR SHARE`, []any{owner},
			f.apply(c, a, c), f.apply(d, b, d))
		f.requireLinkedSequence(t, owner, []int64{1, 2, 3, 4})
	})
}
