package bossloot

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"profitofexile/internal/device"
	"profitofexile/internal/league"
)

type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

const runColumns = `id::text, league, boss, profile_key, profile_version, run_number, date, seed, version, items`

func scanRun(row pgx.Row) (Run, error) {
	var run Run
	var raw []byte
	err := row.Scan(&run.ID, &run.League, &run.Boss, &run.ProfileKey, &run.ProfileVersion, &run.Run, &run.Date, &run.Seed, &run.Version, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return run, ErrNotFound
	}
	if err != nil {
		return run, err
	}
	err = json.Unmarshal(raw, &run.Items)
	return run, err
}

func lockDeviceOwner(ctx context.Context, tx pgx.Tx, fingerprint string) (*int64, error) {
	var ownerID *int64
	err := tx.QueryRow(ctx, `SELECT owner_id FROM devices WHERE fingerprint=$1 FOR SHARE`, fingerprint).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return ownerID, err
}

// lockWrites orders all same-group/profile writes, including deletion and
// historical edits. The transaction lock stays on its owning connection.
func lockWrites(ctx context.Context, tx pgx.Tx, fingerprint string, ownerID *int64, p Profile) error {
	tag, id := "device", any(fingerprint)
	if ownerID != nil {
		tag, id = "owner", *ownerID
	}
	key, _ := json.Marshal([]any{"bossloot", tag, id, p.Boss, p.ProfileKey, p.ProfileVersion})
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, string(key))
	return err
}

// Renumbering describes one stored run and its position in the owner group.
type Renumbering struct {
	Profile
	League      string
	ID          int64
	Fingerprint string
	Date        *time.Time
	OldNumber   int64
	NewNumber   int64
	Duplicate   string
}

type renumberRow struct {
	Renumbering
	seed *string
}

func planProfile(rows []renumberRow) []Renumbering {
	slices.SortFunc(rows, func(a, b renumberRow) int {
		switch {
		case a.Date == nil && b.Date != nil:
			return -1
		case a.Date != nil && b.Date == nil:
			return 1
		case a.Date != nil && b.Date != nil:
			if order := a.Date.Compare(*b.Date); order != 0 {
				return order
			}
		}
		return cmp.Or(cmp.Compare(a.OldNumber, b.OldNumber), cmp.Compare(a.ID, b.ID), cmp.Compare(a.League, b.League))
	})

	type match struct {
		device string
		shared bool
	}
	seeds := make(map[string]match)
	dates := make(map[int64]match)
	for _, row := range rows {
		if row.seed != nil {
			previous, found := seeds[*row.seed]
			seeds[*row.seed] = match{row.Fingerprint, previous.shared || (found && previous.device != row.Fingerprint)}
		}
		if row.Date != nil {
			date := row.Date.UnixMicro()
			previous, found := dates[date]
			dates[date] = match{row.Fingerprint, previous.shared || (found && previous.device != row.Fingerprint)}
		}
	}
	result := make([]Renumbering, 0, len(rows))
	for i, row := range rows {
		row.NewNumber = int64(i) + 1
		switch {
		case row.seed != nil && seeds[*row.seed].shared:
			row.Duplicate = "same seed"
		case row.Date != nil && dates[row.Date.UnixMicro()].shared:
			row.Duplicate = "same date"
		}
		result = append(result, row.Renumbering)
	}
	return result
}

const memberRuns = ` FROM boss_loot_runs WHERE device_id = ANY($1)`

func renumberProfiles(ctx context.Context, tx pgx.Tx, members []string) ([]Profile, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT boss, profile_key, profile_version`+memberRuns+
		` ORDER BY boss, profile_key, profile_version`, members)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Profile])
}

func readProfilePlan(ctx context.Context, tx pgx.Tx, members []string, profile Profile, forUpdate bool) ([]Renumbering, error) {
	query := `SELECT league, id, device_id, date, run_number, seed` + memberRuns +
		` AND boss=$2 AND profile_key=$3 AND profile_version=$4`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	rows, err := tx.Query(ctx, query, members, profile.Boss, profile.ProfileKey, profile.ProfileVersion)
	if err != nil {
		return nil, err
	}
	runs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (renumberRow, error) {
		run := renumberRow{Renumbering: Renumbering{Profile: profile}}
		err := row.Scan(&run.League, &run.ID, &run.Fingerprint, &run.Date, &run.OldNumber, &run.seed)
		return run, err
	})
	if err != nil {
		return nil, err
	}
	return planProfile(runs), nil
}

// PlanRenumber previews the members' new run numbers using plain reads.
func PlanRenumber(ctx context.Context, tx pgx.Tx, members []string) ([]Renumbering, error) {
	profiles, err := renumberProfiles(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	var result []Renumbering
	for _, profile := range profiles {
		mapping, err := readProfilePlan(ctx, tx, members, profile, false)
		if err != nil {
			return nil, err
		}
		result = append(result, mapping...)
	}
	return result, nil
}

// RenumberGroup applies the shared run sequence to all devices in the owner group.
func RenumberGroup(ctx context.Context, tx pgx.Tx, ownerID int64) ([]Renumbering, error) {
	rows, err := tx.Query(ctx, `SELECT fingerprint FROM devices WHERE owner_id=$1 ORDER BY fingerprint`, ownerID)
	if err != nil {
		return nil, err
	}
	members, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	profiles, err := renumberProfiles(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	var result []Renumbering
	for _, profile := range profiles {
		if err := lockWrites(ctx, tx, "", &ownerID, profile); err != nil {
			return nil, err
		}
		mapping, err := readProfilePlan(ctx, tx, members, profile, true)
		if err != nil {
			return nil, err
		}
		if err := applyProfilePlan(ctx, tx, mapping); err != nil {
			return nil, err
		}
		result = append(result, mapping...)
	}
	return result, nil
}

func applyProfilePlan(ctx context.Context, tx pgx.Tx, mapping []Renumbering) error {
	var highest int64
	for _, run := range mapping {
		highest = max(highest, run.OldNumber)
	}
	offset := max(highest, int64(len(mapping)))
	if highest > math.MaxInt64-offset {
		return errors.New("boss loot: run numbers exceed the renumbering range")
	}
	// Park every run above both sequences before assigning final numbers.
	for _, run := range mapping {
		if _, err := tx.Exec(ctx, `UPDATE boss_loot_runs SET run_number = run_number + $3 WHERE league = $1 AND id = $2`, run.League, run.ID, offset); err != nil {
			return err
		}
	}
	for _, run := range mapping {
		if _, err := tx.Exec(ctx, `UPDATE boss_loot_runs SET run_number = $3 WHERE league = $1 AND id = $2`, run.League, run.ID, run.NewNumber); err != nil {
			return err
		}
	}
	return nil
}

// Retention can lock a run before its device, the reverse of the write order.
func (r *Repository) writeTransaction(ctx context.Context, write func(pgx.Tx) error) error {
	var err error
	for range 3 {
		err = pgx.BeginFunc(ctx, r.pool, write)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "40P01" {
			break
		}
	}
	return err
}

func (r *Repository) Submit(ctx context.Context, scope league.Scope, fingerprint string, s Submit) (SubmitOutcome, error) {
	initial := SubmitOutcome{State: "saved", DroppedPositiveKeys: []string{}}
	if err := scope.Validate(); err != nil {
		return initial, err
	}
	if err := s.Validate(); err != nil {
		return initial, err
	}
	out := initial
	err := r.writeTransaction(ctx, func(tx pgx.Tx) error {
		out = initial
		ownerID, err := lockDeviceOwner(ctx, tx, fingerprint)
		if err != nil {
			return err
		}
		if err = lockWrites(ctx, tx, fingerprint, ownerID, s.Profile); err != nil {
			return err
		}
		latest, err := scanRun(tx.QueryRow(ctx, `SELECT `+runColumns+` FROM boss_loot_runs WHERE device_id IN (`+device.GroupDevicesSQL("$1")+`) AND boss=$2 AND profile_key=$3 AND profile_version=$4 ORDER BY run_number DESC LIMIT 1 FOR UPDATE`, fingerprint, s.Boss, s.ProfileKey, s.ProfileVersion))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		// A competing first capture must re-read and compose a versioned effective
		// merge in Rust. Only forceNew may append the immediately repeated seed.
		if s.Mode == "new" && err == nil && latest.League == scope.ID() && latest.Seed != nil && s.Seed != nil && *latest.Seed == *s.Seed {
			return ErrConflict
		}
		if s.Mode == "merge" {
			if errors.Is(err, ErrNotFound) || latest.ID != s.Target.ID || latest.Version != s.Target.ExpectedVersion || latest.League != scope.ID() || latest.Seed == nil || *latest.Seed != *s.Seed {
				return ErrConflict
			}
			if !sameCounted(latest.Items.Counted, s.Items.Counted) {
				return fmt.Errorf("%w: historical counted set cannot change", ErrInvalid)
			}
			for _, key := range s.IncomingPositiveKeys {
				if !slices.Contains(latest.Items.Counted, key) {
					out.DroppedPositiveKeys = append(out.DroppedPositiveKeys, key)
				}
			}
			slices.Sort(out.DroppedPositiveKeys)
			out.Run, err = updateRun(ctx, tx, scope, fingerprint, latest.ID, latest.Version, Items{Quantities: s.Items.Quantities, Counted: latest.Items.Counted})
			return err
		}
		number := latest.Run + 1
		raw, _ := json.Marshal(s.Items)
		out.Run, err = scanRun(tx.QueryRow(ctx, `INSERT INTO boss_loot_runs (league,device_id,boss,profile_key,profile_version,run_number,date,seed,items) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+runColumns, scope.ID(), fingerprint, s.Boss, s.ProfileKey, s.ProfileVersion, number, time.Now().UTC(), s.Seed, raw))
		return err
	})
	return out, err
}
func sameCounted(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, key := range a {
		if !slices.Contains(b, key) {
			return false
		}
	}
	return true
}
func updateRun(ctx context.Context, tx pgx.Tx, scope league.Scope, fingerprint, id string, version int64, items Items) (Run, error) {
	if err := scope.Validate(); err != nil {
		return Run{}, err
	}
	raw, _ := json.Marshal(items)
	run, err := scanRun(tx.QueryRow(ctx, `UPDATE boss_loot_runs SET items=$5,version=version+1 WHERE device_id IN (`+device.GroupDevicesSQL("$1")+`) AND id=$2 AND league=$3 AND version=$4 RETURNING `+runColumns, fingerprint, id, scope.ID(), version, raw))
	if errors.Is(err, ErrNotFound) {
		err = ErrConflict
	}
	return run, err
}

// ownedMutation selects historical scope from an owned row, never client league.
// Re-reading after the profile lock makes concurrent edits/deletes observable.
func (r *Repository) ownedMutation(ctx context.Context, fingerprint, id string, version int64, items *Items) (Run, error) {
	if err := ValidateTarget(id, version); err != nil {
		return Run{}, err
	}
	if items != nil {
		if err := items.Validate(); err != nil {
			return Run{}, err
		}
	}
	var out Run
	err := r.writeTransaction(ctx, func(tx pgx.Tx) error {
		out = Run{}
		ownerID, err := lockDeviceOwner(ctx, tx, fingerprint)
		if err != nil {
			return err
		}
		groupRow := ` FROM boss_loot_runs WHERE device_id IN (` + device.GroupDevicesSQL("$1") + `) AND id=$2`
		var profile Profile
		err = tx.QueryRow(ctx, `SELECT boss, profile_key, profile_version`+groupRow, fingerprint, id).Scan(&profile.Boss, &profile.ProfileKey, &profile.ProfileVersion)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err = lockWrites(ctx, tx, fingerprint, ownerID, profile); err != nil {
			return err
		}
		owned, err := scanRun(tx.QueryRow(ctx, `SELECT `+runColumns+groupRow+` FOR UPDATE`, fingerprint, id))
		if err != nil {
			return err
		}
		scope := league.Historical(owned.League)
		if err = scope.Validate(); err != nil {
			return err
		}
		if owned.Version != version {
			return ErrConflict
		}
		if items != nil {
			if !sameCounted(owned.Items.Counted, items.Counted) {
				return fmt.Errorf("%w: historical counted set cannot change", ErrInvalid)
			}
			owned, err = updateRun(ctx, tx, scope, fingerprint, id, version, Items{Quantities: items.Quantities, Counted: owned.Items.Counted})
		} else {
			tag, deleteErr := tx.Exec(ctx, `DELETE`+groupRow+` AND league=$3 AND version=$4`, fingerprint, id, scope.ID(), version)
			err = deleteErr
			if err == nil && tag.RowsAffected() != 1 {
				err = ErrConflict
			}
		}
		if err == nil {
			out = owned
		}
		return err
	})
	return out, err
}
func (r *Repository) EditOwned(ctx context.Context, device, id string, version int64, items Items) (Run, error) {
	return r.ownedMutation(ctx, device, id, version, &items)
}
func (r *Repository) DeleteOwned(ctx context.Context, device, id string, version int64) error {
	_, err := r.ownedMutation(ctx, device, id, version, nil)
	return err
}

// ListCumulative deliberately spans retained leagues within one profile version.
func (r *Repository) ListCumulative(ctx context.Context, fingerprint string, p Profile, page, size int) (Page, error) {
	out := Page{Page: page, PageSize: size, Items: []Run{}}
	if err := p.Validate(); err != nil {
		return out, err
	}
	if err := ValidatePagination(page, size); err != nil {
		return out, err
	}
	// A repeatable-read snapshot keeps total and page consistent during mutation.
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	groupProfile := ` FROM boss_loot_runs WHERE device_id IN (` + device.GroupDevicesSQL("$1") + `) AND boss=$2 AND profile_key=$3 AND profile_version=$4`
	err = tx.QueryRow(ctx, `SELECT count(*)`+groupProfile, fingerprint, p.Boss, p.ProfileKey, p.ProfileVersion).Scan(&out.Total)
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT `+runColumns+groupProfile+` ORDER BY date DESC NULLS LAST,run_number DESC LIMIT $5 OFFSET $6`, fingerprint, p.Boss, p.ProfileKey, p.ProfileVersion, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		run, e := scanRun(rows)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, run)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	err = tx.Commit(ctx)
	return out, err
}

// StatsCumulative counts eligibility per observation, independent of today's
// settings. nextRun always belongs to the requesting group, even in Collective.
func (r *Repository) StatsCumulative(ctx context.Context, fingerprint string, p Profile, collective bool) (Stats, error) {
	out := Stats{NextRun: 1, Items: map[string]ItemStats{}}
	if err := p.Validate(); err != nil {
		return out, err
	}
	var raw []byte
	err := r.pool.QueryRow(ctx, `WITH group_devices AS (`+device.GroupDevicesSQL("$1")+`), profile AS (
 SELECT * FROM boss_loot_runs WHERE boss=$2 AND profile_key=$3 AND profile_version=$4
 ), selected AS (SELECT * FROM profile WHERE $5 OR device_id IN (SELECT * FROM group_devices)),
 item_totals AS (
 SELECT key, SUM(COALESCE((items->'quantities'->>key)::bigint,0)) AS drops, COUNT(*) AS eligible
 FROM selected CROSS JOIN LATERAL jsonb_array_elements_text(items->'counted') AS keys(key) GROUP BY key
 ) SELECT (SELECT count(*) FROM selected),(SELECT count(DISTINCT device_id) FROM selected),
 (SELECT COALESCE(MAX(run_number),0)+1 FROM profile WHERE device_id IN (SELECT * FROM group_devices)),
 COALESCE((SELECT jsonb_object_agg(key,jsonb_build_object('drops',drops,'eligibleRuns',eligible)) FROM item_totals),'{}'::jsonb)`, fingerprint, p.Boss, p.ProfileKey, p.ProfileVersion, collective).Scan(&out.Runs, &out.Devices, &out.NextRun, &raw)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out.Items)
	return out, err
}
