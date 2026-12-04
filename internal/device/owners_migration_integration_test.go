//go:build integration

package device

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOwnersMigrationLeavesDevicesUnlinked(t *testing.T) {
	t.Run("keep:happy", func(t *testing.T) {
		databaseURL := os.Getenv("DATABASE_URL")
		if databaseURL == "" {
			t.Fatal("DATABASE_URL required")
		}
		ctx := context.Background()
		pool, err := pgxpool.New(ctx, databaseURL)
		if err != nil {
			t.Fatal("configure integration database connection")
		}
		defer pool.Close()

		var ownersExists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('owners') IS NOT NULL`).Scan(&ownersExists); err != nil {
			t.Fatalf("look up owners table: %v", err)
		}
		if !ownersExists {
			t.Fatal("owners table is missing after migrations")
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin device fixture transaction: %v", err)
		}
		defer func() {
			if err := tx.Rollback(ctx); err != nil {
				t.Errorf("roll back device fixture: %v", err)
			}
		}()

		const fingerprint = "a1000000-0000-4000-8000-000000000000"
		var unlinked bool
		err = tx.QueryRow(ctx, `INSERT INTO devices (fingerprint) VALUES ($1) RETURNING owner_id IS NULL`, fingerprint).Scan(&unlinked)
		if err != nil {
			t.Fatalf("insert synthetic device and read devices.owner_id: %v", err)
		}
		if !unlinked {
			t.Fatal("new device has an owner; want devices.owner_id IS NULL")
		}
	})
}
