# internal/db — connection pool and embedded migrations

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Opens the shared `pgxpool` connection pool and owns the embedded golang-migrate
SQL migrations under `migrations/`. It holds no queries or repositories; those
live in the feature packages and use direct `pgx` (ADR-003). League scoping of
tables is owned by `internal/league`, not here.

## Published surface

- `NewPool`: the long-lived processes and operator CLIs under `cmd/` (server,
  collector, league, promote, backtest, optimize, run-v2, boss-loot-import).
- `MigrateUp` with `MigrationsFS`: `cmd/server` applies pending migrations
  before serving; integration tests in `internal/league` and `cmd/server` use
  it to set up schema.
- `NewMigrate`: `cmd/migrate`, the explicit migration CLI.
- `DefaultMaxConns`: the budget the trade-submit writer count in
  `internal/server/handlers` must fit; `trade_submit_pool_share_test.go`
  asserts the share.

## Owner decisions

- [ADR-004](../../docs/adr/004-database-migration-strategy-auto-migrate-on-start-with-golang-migrate.md):
  migrations are embedded, timestamped, and applied on server start; a
  migration error fails startup.
- POE-154: `DefaultMaxConns` is 6 so that server plus collector fit the shared
  pgbouncer pool in front of Postgres. The measured limits are pinned in
  `pool_sizing_test.go`; `POE_DB_MAX_CONNS` overrides it per process.
- POE-420: apps must point at a session-mode pgbouncer pool, because the
  migration advisory lock and the process fences are session-scoped
  (`DefaultMaxConns` doc comment).
- POE-119 / POE-173: every league-scoped relation carries `league` in its
  primary key and references the league registry, pinned by
  `TestScopedRelationsHaveLeagueIdentityAndPrimaryKeys` and
  `TestScopedRelationsReferenceTheLeagueRegistry` in `migrations/`.

## Gotchas

- Never edit a migration that may have been deployed; add a new pair with
  `make migration name=...` (AGENTS.md).
- Anything that starts a fixed number of connection-holding goroutines must
  budget against `DefaultMaxConns`, or it silently takes connections the pool
  sizing already spent.
- `NewMigrate` appends `sslmode=disable` when the URL sets none, because
  golang-migrate's driver otherwise defaults to `require`.
- A new table with a league foreign key must also be listed in
  `league.ScopedTables` (`TestScopedTablesMatchesPublicLeagueForeignKeys`), and
  a new scoped hypertable needs the 21-day retention job of
  [ADR-034](../../docs/adr/034-market-data-is-retained-for-21-days.md)
  (`TestScopedHypertablesCarryTheMarketRetentionPolicy`).

## See also

- [docs/LEAGUE-SCHEMA-MIGRATION-RUNBOOK.md](../../docs/LEAGUE-SCHEMA-MIGRATION-RUNBOOK.md)
- [docs/DATA-RETENTION.md](../../docs/DATA-RETENTION.md)
