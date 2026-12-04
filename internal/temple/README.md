# internal/temple — Temple market read model

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Builds the aggregated temple market the desktop temple module polls
(POE-255, POE-258): each room-tier's sale delta over the floor and the price of
every unique in the upgrade table. It reads the seven poe.ninja item-overview
categories the collector stores in `item_snapshots` and serves the result from
memory. It is not the collector (which writes those rows) and not the desktop
room valuation.

## Published surface

- `cmd/server/main.go`: `NewRepository`, `NewCache`, `NewService`.
- `cmd/server/recompute_runtime.go`: `Topics` (subscription list),
  `IsFeedEndpoint` (event dispatch), `Service.Trigger` and
  `Service.HandleEvent`.
- `internal/server/server.go` and `handlers/temple.go`: `Cache`, `Service`,
  `EmptyMarket` for `GET /api/analysis/temple-market`.

## Owner decisions

- A room is sellable only when its trailing 24h median is at least one divine
  above the floor; without a divine rate every sale is closed (POE-536,
  `aboveFloorDivinePremium`, `FloorRule`).
- Thin lines are flagged, never hidden: `lowConfidence` uses POE-131's rule,
  with a zero median read as 1 (POE-315); `windowPriced` follows POE-252
  ([ADR-015](../../docs/adr/015-exchange-quality-gates-live-client-side-the-server-serves-everything-sane.md),
  [ADR-017](../../docs/adr/017-no-default-engine-floor-may-hide-a-live-market.md),
  [ADR-018](../../docs/adr/018-flags-mark-they-never-order.md)).
- The client judges staleness; the server reports `AsOf` and never withholds
  on age (POE-258).
- The served item set comes from `unique_upgrades.json`, generated from the
  chest uniques in `desktop/src-tauri/src/temple/drops.rs` (POE-416). Vials
  are no longer served (POE-366).
- The seven feeds live in one embedded `feeds.json` (POE-432).
- Reads are league-scoped
  ([ADR-009](../../docs/adr/009-league-scoped-repository-convention.md)).
  Icons must be pre-seeded before deploy
  ([ADR-012](../../docs/adr/012-icons-are-pre-seeded-from-an-allowed-ip-and-cached-by-content-address.md)).

## Gotchas

- The sale gate reads `exchange.DivineRateReader`. A boot recompute that runs
  before the rate loads serves every room closed until the next item tick;
  `seedCaches` in `cmd/server/recompute_runtime.go` orders this.
- `feeds.json` must match `collector.ItemEndpoints` one for one;
  `TestFeeds_matchCollectorItemEndpoints` checks it without importing the
  collector into production code.
- Edit the upgrade pairs in `drops.rs`, not the JSON; the Rust test
  `unique_upgrades_json_matches_the_chest_uniques` keeps them in step.
- `Cache.For` panics on a league mismatch. A nil `Cache` reads as COLD.
  A warm empty market must marshal `rooms` as `[]`, not `null` (`copyMarket`).
- The handler has no database fallback; a COLD read serves `EmptyMarket`.
- Every query is time-bounded; `NewestLines` looks back at most a week.
  `RoomWindowMedians` interpolates on even counts, unlike `medianOf`.
- `Trigger` coalesces the seven near-simultaneous feed events (POE-427).

## See also

- [Temple lifecycle](../../docs/TEMPLE-LIFECYCLE.md)
- [Analysis cache](../../docs/ANALYSIS-CACHE.md)
- [Game facts](../../docs/GAME-FACTS.md)
- [Icons](../../docs/ICONS.md)
