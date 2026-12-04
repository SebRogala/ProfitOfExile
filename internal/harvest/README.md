# internal/harvest — Harvest Flipping server read model

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Serves Harvest Flipping's live prices and tiers (POE-286). It embeds the
Harvest family data, prices each family item and the three lifeforce colours
from the stored Currency Exchange rows, and tiers each family through
`internal/price/tier`. `GET /api/harvest` reads its cache. It does not ingest
anything and does not own the exchange rows; `internal/exchange` does.

## Published surface

- `cmd/server/main.go`: `NewCache`, `NewService`; `cmd/server/recompute_runtime.go`
  calls `Service.Trigger` at boot and `Service.HandleEvent` on the exchange
  collector event.
- `cmd/server/harvest_publisher.go` and `internal/server/handlers/mercure.go`:
  `Cache`, `UpdatedTopic` (`poe/harvest/updated`).
- `internal/server/handlers/harvest.go`: `Cache`, `Snapshot`, `Service`,
  `Families`, `Family`, `Weights`, `ItemPrice`, `LifeforcePrice`,
  `FamilyTiers`.
- `cmd/harvest-tiers`: `ClassifyFamilies`, `FamilyTiers`, to write the
  desktop tiers fixture.

## Owner decisions

- Prices are `exchange.PooledVWAP` over the horizon window, with
  `NewestHourVWAP` before the window as the last-seen fallback; direction
  mapping lives only in `internal/exchange` (POE-340).
- Tiers have no price cutoff and unknown depth (`tierPolicy` in `tiers.go`;
  [ADR-026](../../docs/adr/026-price-tiering-is-one-leaf-package-callers-own-eligibility-and-cutoff.md),
  POE-283).
- The client refetches on Harvest's own `poe/harvest/updated` event, sent
  after both horizons are stored, not on the exchange update (POE-289).
- The response carries the app-wide divine rate (POE-339).
- Recompute runs through `coalesce.Coalescer` (POE-427).
- 3.30 family rows were removed and some weights are provisional (POE-372).

## Gotchas

- `familydata/families.json` must stay byte-identical to
  `desktop/src/lib/harvest/__fixtures__/harvest.json`; `families_test.go`
  fails otherwise. Edit the desktop fixture and copy it over.
- `Cache` stays COLD while the league has no stored hour. This differs from
  `exchange.Cache`, which warms an empty league. `Recompute` leaves the cache
  untouched and does not notify on an empty league or an error.
- One `Snapshot` per horizon holds prices and tiers from the same recompute,
  so a reader never mixes two recomputes. `Set` and `Snapshot` deep-copy.
- A recompute loads 72 hours (`loadSpanHours`) to cover the 24-hour horizon
  plus the last-seen lookback. A weighted type with no chaos trade in those
  hours is still tiered from its newest chaos trade within 7 days
  (`tierLookbackHours`, POE-290); that older span is loaded only when such a
  type exists, and its served chaos stays nil.
- A missing price is nil, never zero. A lifeforce colour is present only when
  both its chaos and per-divine values are known.
- `/api/harvest` defaults to the `day` horizon; the exchange plays route
  defaults to `recent`.

## See also

- [Analysis cache](../../docs/ANALYSIS-CACHE.md)
- [Collector endpoints](../../docs/COLLECTOR-ENDPOINTS.md)
