# internal/bossloot — boss loot observation store

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Stores versioned boss loot runs in `boss_loot_runs` and reads them back as paged history and drop statistics.
Runs belong to the recording device's owner group. An unlinked device is its own group.
It validates the storage shape: profile keys, the counted item set, positive quantities, merge targets and paging bounds.
It is not the loot-pool authority. It never checks whether an item can drop from a boss; the desktop's Rust side owns profiles, matching and the effective selection.
It has no HTTP code; `internal/server/handlers` (`boss_loot.go`) maps its errors to status codes.

## Published surface

- `Repository` / `NewRepository` with `Submit`, `ListCumulative`, `StatsCumulative`, `EditOwned`, `DeleteOwned` — used by `internal/server/handlers` (built in `cmd/server/router_deps.go`).
- `Profile`, `Submit`, `Items`, and the response shapes `Run`, `SubmitOutcome`, `Page`, `Stats`, `ItemStats` — the JSON wire types of `/api/boss-loot/*`.
- `ValidateTarget`, `ValidatePagination` — reused by the handler to reject bad path and query input before the repository call.
- `ErrInvalid`, `ErrNotFound`, `ErrConflict` — sentinels the handler maps to 400, 404 and 409.
- `cmd/boss-loot-import` uses `Profile` and `Items` to write the seed rows.

## Owner decisions

- ADR-028 (`docs/adr/028-boss-loot-capture-and-ownership.md`): Rust owns capture, profiles and submission; this package owns durable observations and optimistic row versions only. Implemented in POE-317.
- ADR-009: new runs are admitted under the resolved `league.Scope`; edits and deletes take their scope from the owned row (`league.Historical`), never from the client. `Submit.League` is informational only.
- ADR-011 (amended by POE-317): `boss_loot_runs` is not in `league.ScopedTables` and survives rollover wipes. Its device link follows the two-year device-data retention in `docs/DATA-RETENTION.md`.
- POE-317: `ListCumulative` and `StatsCumulative` deliberately span every retained league within one profile version.
- POE-336: `contract_test.go` writes the desktop contract goldens `desktop/contracts/boss-loot-{submit,runs,stats}.json`, which `desktop/src-tauri/src/loot_api.rs` reads.

## Gotchas

- Every write locks the caller's device row `FOR SHARE`, then takes a transaction advisory lock per group and profile (`lockWrites`). `ownedMutation` looks up the profile before the advisory lock and reads the run `FOR UPDATE` after it.
- Any group member can edit or delete a group run. New runs retain the fingerprint of the device that submitted them.
- The counted set of a stored run never changes. Merge and edit reject a different set (`sameCounted`) and always persist the stored `Counted`.
- A `new` submit whose seed and league match the latest run returns `ErrConflict`; the client must re-read and send a `merge`. Only `forceNew` appends a repeated seed.
- An update or delete that matches no row (stale `version`) becomes `ErrConflict`, not `ErrNotFound`.
- `StatsCumulative` counts each item's eligible runs from that run's stored counted set. `NextRun` comes from the requesting group in both Own and Collective.
- `ListCumulative` reads total and page in one repeatable-read, read-only transaction so they stay consistent under concurrent writes.
- Changing a JSON field on a model type changes the desktop contract. Regenerate the goldens with the `-update` command named in `contract_test.go` and update `loot_api.rs`.

## See also

- [Boss loot lifecycle](../../docs/BOSS-LOOT-LIFECYCLE.md) — states, API routes and the seed import.
- [ADR-028](../../docs/adr/028-boss-loot-capture-and-ownership.md)
- [Device data retention](../../docs/DATA-RETENTION.md)
