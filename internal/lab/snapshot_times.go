package lab

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"profitofexile/internal/league"
)

// LatestTwoSnapshotTimes returns the newest gem_snapshots time for scope and
// the newest distinct time before it. An empty second query yields a zero prev.
// Any other query error returns two zero times and the error.
func (r *Repository) LatestTwoSnapshotTimes(ctx context.Context, scope league.Scope) (last, prev time.Time, err error) {
	if err = r.pool.QueryRow(ctx,
		`SELECT time FROM gem_snapshots WHERE league = $1 ORDER BY time DESC LIMIT 1`, scope.ID(),
	).Scan(&last); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if err = r.pool.QueryRow(ctx,
		`SELECT time FROM gem_snapshots WHERE league = $1 AND time < $2 ORDER BY time DESC LIMIT 1`, scope.ID(), last,
	).Scan(&prev); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, time.Time{}, err
	}
	return last, prev, nil
}
