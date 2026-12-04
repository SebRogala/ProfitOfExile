package device

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrAmbiguousPrefix is returned by GetByPrefix when the prefix matches
// more than one device fingerprint.
var ErrAmbiguousPrefix = errors.New("device: ambiguous fingerprint prefix — matches multiple devices")

// ErrNotFound is returned when no device matches the query.
var ErrNotFound = errors.New("device: not found")

// ErrOwnerConflict indicates a missing device or an attempt to combine separate owners.
var ErrOwnerConflict = errors.New("device: owner conflict")

// ErrOwnerChanged indicates the caller must roll back and restart with fresh ownership.
var ErrOwnerChanged = errors.New("device ownership changed while linking")

var (
	ErrNotRegistered      = errors.New("device: registration required")
	ErrRoleNotSelfManaged = errors.New("device: role is not self-managed")
	ErrBetaStateChanged   = errors.New("device: beta eligibility changed")
)

type deviceQueries interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Repository handles device persistence in PostgreSQL.
type Repository struct {
	db deviceQueries
}

// NewRepository creates a device repository backed by a connection pool or transaction.
func NewRepository(db deviceQueries) *Repository {
	return &Repository{db: db}
}

// GroupDevicesSQL selects the caller and its owner peers. Pass a SQL parameter
// placeholder, such as "$1".
func GroupDevicesSQL(param string) string {
	return `SELECT ` + param + `::text UNION
SELECT g.fingerprint FROM devices s JOIN devices g ON g.owner_id = s.owner_id WHERE s.fingerprint = ` + param
}

// OwnerPlan describes the owner and full membership that linking would produce.
type OwnerPlan struct {
	OwnerID int64
	Members []string
}

type ownerDevice struct {
	Fingerprint string
	OwnerID     pgtype.Int8
}

func readOwnerDevices(ctx context.Context, tx pgx.Tx, fingerprints []string, lock bool) ([]ownerDevice, error) {
	query := `SELECT fingerprint, owner_id FROM devices
		WHERE fingerprint = ANY($1) ORDER BY fingerprint`
	if lock {
		query += ` FOR UPDATE`
	}
	rows, err := tx.Query(ctx, query, fingerprints)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ownerDevice])
}

// ResolveOwner locks owners before their named devices in a read-committed transaction.
func ResolveOwner(ctx context.Context, tx pgx.Tx, fingerprints []string) (OwnerPlan, error) {
	named := make(map[string]struct{}, len(fingerprints))
	for _, fingerprint := range fingerprints {
		named[fingerprint] = struct{}{}
	}
	if len(named) == 0 {
		return OwnerPlan{}, fmt.Errorf("%w: no devices specified", ErrOwnerConflict)
	}

	before, err := readOwnerDevices(ctx, tx, fingerprints, false)
	if err != nil {
		return OwnerPlan{}, err
	}
	if len(before) != len(named) {
		return OwnerPlan{}, fmt.Errorf("%w: a device no longer exists", ErrOwnerConflict)
	}
	var ownerIDs []int64
	for _, row := range before {
		if row.OwnerID.Valid {
			ownerIDs = append(ownerIDs, row.OwnerID.Int64)
		}
	}
	// A link waiting for an owner must leave device rows available for renumbering's foreign-key checks.
	rows, err := tx.Query(ctx, `SELECT id FROM owners WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ownerIDs)
	if err != nil {
		return OwnerPlan{}, err
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return OwnerPlan{}, err
	}
	locked, err := readOwnerDevices(ctx, tx, fingerprints, true)
	if err != nil {
		return OwnerPlan{}, err
	}
	if !slices.Equal(before, locked) {
		return OwnerPlan{}, ErrOwnerChanged
	}

	var plan OwnerPlan
	switch len(owners) {
	case 0:
		for _, row := range locked {
			plan.Members = append(plan.Members, row.Fingerprint)
		}
		return plan, nil
	case 1:
		plan.OwnerID = owners[0]
	default:
		return OwnerPlan{}, fmt.Errorf("%w: devices belong to different owners", ErrOwnerConflict)
	}

	rows, err = tx.Query(ctx, `SELECT fingerprint FROM devices
		WHERE owner_id=$1 OR fingerprint = ANY($2) ORDER BY fingerprint`, plan.OwnerID, fingerprints)
	if err != nil {
		return OwnerPlan{}, err
	}
	plan.Members, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return plan, err
}

// LinkOwner associates the named devices with one owner in the caller's transaction.
func LinkOwner(ctx context.Context, tx pgx.Tx, fingerprints []string) (int64, error) {
	plan, err := ResolveOwner(ctx, tx, fingerprints)
	if err != nil {
		return 0, err
	}
	if plan.OwnerID == 0 {
		if err := tx.QueryRow(ctx, `INSERT INTO owners DEFAULT VALUES RETURNING id`).Scan(&plan.OwnerID); err != nil {
			return 0, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE devices SET owner_id=$1 WHERE fingerprint = ANY($2)`, plan.OwnerID, fingerprints)
	return plan.OwnerID, err
}

// Upsert inserts a new device or updates last_seen and app_version for an
// existing one. Returns the full device record after the upsert.
func (r *Repository) Upsert(ctx context.Context, fingerprint, appVersion string) (*Device, error) {
	var d Device
	err := r.db.QueryRow(ctx,
		`INSERT INTO devices (fingerprint, app_version)
		 VALUES ($1, $2)
		 ON CONFLICT (fingerprint) DO UPDATE
		   SET last_seen = NOW(), app_version = COALESCE(EXCLUDED.app_version, devices.app_version)
		 RETURNING fingerprint, alias, role, banned, app_version, first_seen, last_seen`,
		fingerprint, nilIfEmpty(appVersion),
	).Scan(&d.Fingerprint, &d.Alias, &d.Role, &d.Banned, &d.AppVersion, &d.FirstSeen, &d.LastSeen)
	if err != nil {
		return nil, fmt.Errorf("device upsert %q: %w", fingerprint, err)
	}
	return &d, nil
}

// GetByPrefix finds a device whose fingerprint starts with the given prefix.
// Returns ErrAmbiguousPrefix if more than one device matches, and ErrNotFound
// if none match. Used by the promote CLI for short-prefix lookups.
func (r *Repository) GetByPrefix(ctx context.Context, prefix string) (*Device, error) {
	rows, err := r.db.Query(ctx,
		`SELECT fingerprint, alias, role, banned, app_version, first_seen, last_seen
		 FROM devices
		 WHERE LEFT(fingerprint, LENGTH($1)) = $1
		 LIMIT 2`,
		prefix,
	)
	if err != nil {
		return nil, fmt.Errorf("device get by prefix %q: %w", prefix, err)
	}
	defer rows.Close()

	var devices []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.Fingerprint, &d.Alias, &d.Role, &d.Banned, &d.AppVersion, &d.FirstSeen, &d.LastSeen); err != nil {
			return nil, fmt.Errorf("device scan: %w", err)
		}
		devices = append(devices, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("device rows: %w", err)
	}

	switch len(devices) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return &devices[0], nil
	default:
		return nil, ErrAmbiguousPrefix
	}
}

// ListIdentified returns all devices that have an alias set (alias IS NOT NULL).
// Used by the promote CLI to show known devices.
func (r *Repository) ListIdentified(ctx context.Context) ([]Device, error) {
	rows, err := r.db.Query(ctx,
		`SELECT fingerprint, alias, role, banned, app_version, first_seen, last_seen
		 FROM devices
		 WHERE alias IS NOT NULL
		 ORDER BY last_seen DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("device list identified: %w", err)
	}
	defer rows.Close()

	return collectDevices(rows)
}

// SetRole updates the role and optionally the alias for a device.
// An empty alias string leaves the existing alias unchanged.
func (r *Repository) SetRole(ctx context.Context, fingerprint, role, alias string) error {
	var ct pgconn.CommandTag
	var err error

	if alias != "" {
		ct, err = r.db.Exec(ctx,
			`UPDATE devices SET role = $2, alias = $3 WHERE fingerprint = $1`,
			fingerprint, role, alias,
		)
		if err != nil {
			return fmt.Errorf("device set role+alias %q: %w", fingerprint, err)
		}
	} else {
		ct, err = r.db.Exec(ctx,
			`UPDATE devices SET role = $2 WHERE fingerprint = $1`,
			fingerprint, role,
		)
		if err != nil {
			return fmt.Errorf("device set role %q: %w", fingerprint, err)
		}
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAlias updates just the alias for a device. Used by the identify endpoint.
func (r *Repository) SetAlias(ctx context.Context, fingerprint, alias string) error {
	ct, err := r.db.Exec(ctx,
		`UPDATE devices SET alias = $2 WHERE fingerprint = $1`,
		fingerprint, alias,
	)
	if err != nil {
		return fmt.Errorf("device set alias %q: %w", fingerprint, err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetOwnBeta changes the beta setting of a registered, unbanned user or beta device.
func (r *Repository) SetOwnBeta(ctx context.Context, fingerprint string, beta bool) (*Device, error) {
	role := RoleUser
	if beta {
		role = RoleBeta
	}

	var d Device
	err := r.db.QueryRow(ctx,
		`UPDATE devices SET role = $2
		 WHERE fingerprint = $1 AND role = ANY($3) AND alias IS NOT NULL AND alias <> '' AND NOT banned
		 RETURNING fingerprint, alias, role, banned, app_version, first_seen, last_seen`,
		fingerprint, role, []string{RoleUser, RoleBeta},
	).Scan(&d.Fingerprint, &d.Alias, &d.Role, &d.Banned, &d.AppVersion, &d.FirstSeen, &d.LastSeen)
	if err == nil {
		return &d, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("device set own beta: %w", err)
	}

	err = r.db.QueryRow(ctx, `SELECT role, alias, banned FROM devices WHERE fingerprint=$1`, fingerprint).
		Scan(&d.Role, &d.Alias, &d.Banned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotRegistered
	}
	if err != nil {
		return nil, fmt.Errorf("device read beta eligibility: %w", err)
	}
	if d.Role != RoleUser && d.Role != RoleBeta {
		return nil, ErrRoleNotSelfManaged
	}
	if d.Alias == nil || *d.Alias == "" || d.Banned {
		return nil, ErrNotRegistered
	}
	return nil, ErrBetaStateChanged
}

// List returns all devices ordered by last_seen descending.
// Used by the admin devices endpoint.
func (r *Repository) List(ctx context.Context) ([]Device, error) {
	rows, err := r.db.Query(ctx,
		`SELECT fingerprint, alias, role, banned, app_version, first_seen, last_seen
		 FROM devices
		 ORDER BY last_seen DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("device list: %w", err)
	}
	defer rows.Close()

	return collectDevices(rows)
}

// DeviceStats holds aggregate device statistics.
type DeviceStats struct {
	Total      int
	Active8h   int
	Active24h  int
	Active7d   int
	Identified int
	Banned     int
	ByRole     map[string]int
	ByVersion  map[string]int
}

// Stats returns aggregate device statistics.
func (r *Repository) Stats(ctx context.Context) (*DeviceStats, error) {
	s := &DeviceStats{ByRole: make(map[string]int), ByVersion: make(map[string]int)}

	// Exclusive activity buckets: each device counted in exactly one window.
	// Active8h + Active24h + Active7d + (implicit inactive) = Total.
	err := r.db.QueryRow(ctx, `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE last_seen > NOW() - INTERVAL '8 hours'),
		COUNT(*) FILTER (WHERE last_seen > NOW() - INTERVAL '24 hours' AND last_seen <= NOW() - INTERVAL '8 hours'),
		COUNT(*) FILTER (WHERE last_seen > NOW() - INTERVAL '7 days' AND last_seen <= NOW() - INTERVAL '24 hours'),
		COUNT(*) FILTER (WHERE alias IS NOT NULL),
		COUNT(*) FILTER (WHERE banned = true)
		FROM devices`).Scan(&s.Total, &s.Active8h, &s.Active24h, &s.Active7d, &s.Identified, &s.Banned)
	if err != nil {
		return nil, fmt.Errorf("device stats: %w", err)
	}

	// By role
	rows, err := r.db.Query(ctx, `SELECT role, COUNT(*) FROM devices GROUP BY role`)
	if err != nil {
		return nil, fmt.Errorf("device stats by role: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		var count int
		if err := rows.Scan(&role, &count); err != nil {
			return nil, fmt.Errorf("device stats scan role: %w", err)
		}
		s.ByRole[role] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("device stats rows role: %w", err)
	}

	// By version
	rows2, err := r.db.Query(ctx, `SELECT COALESCE(app_version, 'unknown'), COUNT(*) FROM devices GROUP BY app_version`)
	if err != nil {
		return nil, fmt.Errorf("device stats by version: %w", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var version string
		var count int
		if err := rows2.Scan(&version, &count); err != nil {
			return nil, fmt.Errorf("device stats scan version: %w", err)
		}
		s.ByVersion[version] = count
	}
	if err := rows2.Err(); err != nil {
		return nil, fmt.Errorf("device stats rows version: %w", err)
	}

	return s, nil
}

// collectDevices scans all rows into a Device slice.
func collectDevices(rows pgx.Rows) ([]Device, error) {
	var devices []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.Fingerprint, &d.Alias, &d.Role, &d.Banned, &d.AppVersion, &d.FirstSeen, &d.LastSeen); err != nil {
			return nil, fmt.Errorf("device scan: %w", err)
		}
		devices = append(devices, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("device rows: %w", err)
	}
	return devices, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
