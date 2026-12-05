# internal/retention — device-data retention purge

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Enforces the device-data retention policy: rows older than the retention period
lose their device link, inactive devices are deleted, and inactive banned
devices keep only their ban record. It does not expire league market data.

## Published surface

- `NewPurger`, `Purger.Run`: used only by `cmd/server`, which runs the purge at
  start and then every 24 h on the fenced `serviceCtx`, whether or not trade
  is enabled.
- `Purger.Purge`, `Purger.Cutoff`, `Counts`, `RetentionYears`: one run and its
  result, used by the integration tests.

## Owner decisions

- POE-396: two calendar years (`RetentionYears`), so the cutoff is the same
  date two years back across leap days. Identified devices (alias or role) are
  deleted too. Inactive banned devices keep their ban record
  (`clearBannedDevicesSQL`).
- [ADR-034](../../docs/adr/034-market-data-is-retained-for-21-days.md):
  market-data retention is a separate policy, not this job.

## Gotchas

- All statements run in one transaction. Inactive devices are selected
  `FOR UPDATE`, so a concurrent `device.Repository.Upsert` waits and then
  inserts a fresh row (`lockInactiveDevicesSQL`).
- `boss_loot_runs` is unlinked from deleted devices by its `ON DELETE SET NULL`
  foreign key, not by an explicit statement, so `Counts.BossLootRuns` counts
  only the age-based nulling.
- `Counts.LinkCodes` counts directly deleted expired link codes. See the
  [device retention policy](../../docs/DATA-RETENTION.md#devices).
- A failed run is logged and retried on the next tick; `Run` never returns an
  error.

## See also

- [docs/DATA-RETENTION.md](../../docs/DATA-RETENTION.md) — canonical policy
  and per-table detail.
