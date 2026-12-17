//go:build integration

package lab

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/league"
)

func TestLatestTwoSnapshotTimes_ReturnsNewestAndPreviousDistinctTimes(t *testing.T) {
	pool := labIntegrationPool(t)
	id := fmt.Sprintf("snaptimes-%d", time.Now().UnixNano())
	registerLeague(t, pool, id)
	cleanupLeagueSnapshots(t, pool, id)
	newest := time.Date(2099, 5, 1, 12, 0, 0, 0, time.UTC)
	older := newest.Add(-40 * time.Minute)
	seedGemSnapshot(t, pool, id, newest, "Snap Gem A", "20/20", true, false, 10, 5, "BLUE")
	seedGemSnapshot(t, pool, id, newest, "Snap Gem B", "20/20", true, false, 10, 5, "BLUE")
	seedGemSnapshot(t, pool, id, older, "Snap Gem A", "20/20", true, false, 10, 5, "BLUE")

	last, prev, err := NewRepository(pool).LatestTwoSnapshotTimes(context.Background(), league.Historical(id))
	if err != nil {
		t.Fatalf("LatestTwoSnapshotTimes: %v", err)
	}
	if !last.Equal(newest) || !prev.Equal(older) {
		t.Fatalf("(last, prev) = (%v, %v), want (%v, %v)", last, prev, newest, older)
	}
}

func TestLatestTwoSnapshotTimes_NoRowsReturnsAnError(t *testing.T) {
	pool := labIntegrationPool(t)
	id := fmt.Sprintf("snaptimes-empty-%d", time.Now().UnixNano())
	registerLeague(t, pool, id)

	_, _, err := NewRepository(pool).LatestTwoSnapshotTimes(context.Background(), league.Historical(id))
	if err == nil {
		t.Fatal("LatestTwoSnapshotTimes on a league without snapshots returned no error")
	}
}

func TestLatestTwoSnapshotTimes_KeepRegression_ReturnsSecondQueryError(t *testing.T) {
	pool := labIntegrationPool(t)
	id := fmt.Sprintf("snaptimes-canceled-%d", time.Now().UnixNano())
	registerLeague(t, pool, id)
	cleanupLeagueSnapshots(t, pool, id)
	newest := time.Date(2099, 5, 1, 12, 0, 0, 0, time.UTC)
	seedGemSnapshot(t, pool, id, newest, "Snap Gem A", "20/20", true, false, 10, 5, "BLUE")
	seedGemSnapshot(t, pool, id, newest.Add(-40*time.Minute), "Snap Gem A", "20/20", true, false, 10, 5, "BLUE")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = cancelAfterSuccessfulQuery{cancel: cancel}
	cancelingPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open pool with cancellation tracer: %v", err)
	}
	t.Cleanup(cancelingPool.Close)

	_, _, err = NewRepository(cancelingPool).LatestTwoSnapshotTimes(ctx, league.Historical(id))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("LatestTwoSnapshotTimes with canceled second query returned error %v, want context.Canceled", err)
	}
}

// Callers silently treat a lookup error as an unknown snapshot interval.
func TestLatestTwoSnapshotTimes_KeepCritical_OneSnapshotReturnsZeroPrevious(t *testing.T) {
	pool := labIntegrationPool(t)
	id := fmt.Sprintf("snaptimes-single-%d", time.Now().UnixNano())
	registerLeague(t, pool, id)
	cleanupLeagueSnapshots(t, pool, id)
	newest := time.Date(2099, 5, 1, 12, 0, 0, 0, time.UTC)
	seedGemSnapshot(t, pool, id, newest, "Snap Gem A", "20/20", true, false, 10, 5, "BLUE")

	last, prev, err := NewRepository(pool).LatestTwoSnapshotTimes(context.Background(), league.Historical(id))
	if !last.Equal(newest) || !prev.IsZero() || err != nil {
		t.Fatalf("(last, prev, err) = (%v, %v, %v), want (%v, zero time, nil)", last, prev, err, newest)
	}
}

type cancelAfterSuccessfulQuery struct {
	cancel context.CancelFunc
}

func (cancelAfterSuccessfulQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (tracer cancelAfterSuccessfulQuery) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err == nil {
		tracer.cancel()
	}
}
