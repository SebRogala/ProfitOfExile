# internal/league — league scope, process fences and rollover administration

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Owns the database-backed league scope that every league-scoped read and write
carries, the Postgres advisory-lock fences that keep one writer per role, and
the guarded rollover operations (prepare, activate, wipe). It does not run
queries for feature data; feature repositories take a `Scope` and filter by it
themselves (ADR-009).

## Published surface

- `Scope` with `Validate`, `Admit`, `ID`, `Revision`: taken by nearly every
  repository in `internal/lab`, `internal/exchange`, `internal/trade`,
  `internal/temple`, `internal/harvest`, `internal/bossloot`,
  `internal/collector`, `internal/price/book` and `internal/server`.
  `Admit` gates client-claimed leagues in `internal/server` (trade tick,
  `handlers/league_admission.go`) and `internal/price/book`.
- `Resolve` (runtime league from `runtime_config`) and `Historical` (explicit
  non-runtime league): `cmd/*` tools, `cmd/server` recompute runtime,
  `internal/bossloot`.
- `AcquireFencedScope`, `ProcessLock` (`Supervise`, `CheckHeld`, `Release`),
  `AcquireProcessLock` and the lock keys `ServerLockKey`, `RuntimeLockKey`,
  `DataLockKey`: `cmd/server` and `cmd/collector` boot fences and the delayed
  recompute.
- `RunAdmin`, `Prepare`, `Activate`, `ReadStatus`, `PreviewWipe`, `Wipe`:
  only `cmd/league`, the rollover CLI.
- `ScopedTables`: the registry of league-scoped tables in wipe order.

## Owner decisions

- [ADR-009](../../docs/adr/009-league-scoped-repository-convention.md)
  (POE-119; see its Amended sections): resolve the scope once at the
  lifecycle boundary and pass it through every scoped read and write.
- POE-319: trade contributions are admitted by exact league name before any
  side effect (`Scope.Admit`).
- POE-127: rollover is prepare, activate, then wipe, each through `RunAdmin`;
  dry runs roll back. Wipe truncates by default and deletes only with explicit
  opt-in when other leagues share a table.
- [ADR-011](../../docs/adr/011-wipe-the-outgoing-league-at-rollover-preserve-it-as-a-dump.md):
  the outgoing league is wiped at rollover and kept as a dump; `ScopedTables`
  is that wipe set. ADR-034 (POE-399) removed `trend_results` from it.
- POE-118: `ProcessLock.Supervise` cancels the server's `serviceCtx` with
  `ErrFenceLost` when the fence connection dies.

## Gotchas

- A session advisory lock lives on one connection, so `ProcessLock` holds a
  dedicated pooled connection until `Release`. Taking the lock through
  `pool.Exec` would release it at once and make the fence inert.
- The zero `Scope` matches no rows instead of failing; repositories must call
  `Validate`, which returns `ErrUnscoped`.
- `AcquireFencedScope` resolves the scope after taking the fence, because
  `Activate` needs the fences free. A scope read before waiting out a peer's
  fence could already be stale.
- `ServerLockKey` and `RuntimeLockKey` are distinct so a co-located server and
  collector fence independently. `Wipe` and `Activate` refuse with
  `ErrServerRunning` or `ErrCollectorRunning` while either holds its fence;
  `PreviewWipe` does not need them stopped.
- `AcquireProcessLockWait` retries only `ErrLockHeld`, to survive a deploy
  handoff. The delayed recompute uses fail-fast `AcquireProcessLock` on
  purpose, so it skips a contended cycle.
- A new table with a league foreign key must join `ScopedTables`; boss loot
  runs are the one accepted exception (`TestScopedTablesMatchesPublicLeagueForeignKeys`).

## See also

- [docs/LEAGUE-SCHEMA-MIGRATION-RUNBOOK.md](../../docs/LEAGUE-SCHEMA-MIGRATION-RUNBOOK.md) — the rollover procedure.
