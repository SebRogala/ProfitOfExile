# internal/exchange — Currency Exchange feed, plays engine and divine rate

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Reads Path of Exile's public currency-exchange feed hour by hour, stores the
active league's market rows, and ranks flip and one-hop "plays" from them. It
also owns the app-wide divine→chaos rate and the exchange item asset (names,
icons, sidebar categories). It is not the gem/lab analysis stack and must not
borrow from it. The long-form contract is the package comment in `doc.go`;
read it before changing the engine.

## Published surface

- Ingest (`cmd/collector`): `NewClient`, `NewRepository`, `NewRunner`,
  `RunnerConfig`, `RealmPC`; the runner publishes on `Topic`.
- Server wiring (`cmd/server`, `internal/server`): `NewService`, `Service`,
  `NewCache`, `Cache`, `Config`, `DefaultConfig`, `HorizonConfig`,
  `NewDebouncer`, `DefaultUpdateDebounce`, `UpdatedTopic`, `UpdatePayload`,
  `PlaysPager`, `ScopedPlaysPager`; `Service.Trigger` and `HandleEvent` from
  `cmd/server/recompute_runtime.go`.
- HTTP (`internal/server/handlers/currency_exchange.go`): `Play`, `Leg`,
  `Horizon*`, `Mode*`, `ParsePlaysPageQuery`, `IsPagedRequest`, `PlaysPage`,
  `DisplayName`, `Humanize`, `LookupItem`, `IconPath`, `Categories`,
  `UnknownItems`, `LastUpdated`. `IconURLs` feeds `internal/server/icon_sets.go`.
- Divine rate: `NewDivineRateReader` / `DivineRateReader`, read by the
  exchange, harvest, analysis and exceptional-supports handlers and by
  `internal/temple`.
- Row readers for other pillars (`internal/harvest`): `RowSource`,
  `StoredRow`, `PooledVWAP`, `NewestHourVWAP`, `ChaosID`, `DivineID`.

## Owner decisions

- Displayed prices are one hour's realized print; Expected ROI is a cross-hour
  fill simulation and the ranking key (POE-193,
  [ADR-016](../../docs/adr/016-expected-roi-is-a-cross-hour-simulation-displayed-prices-stay-single-hour.md)).
  Its parameters are a calibration and have no env override.
- No default engine floor may hide a live market; quality gates live in the
  client
  ([ADR-017](../../docs/adr/017-no-default-engine-floor-may-hide-a-live-market.md),
  [ADR-015](../../docs/adr/015-exchange-quality-gates-live-client-side-the-server-serves-everything-sane.md),
  POE-191). Flags mark and never order
  ([ADR-018](../../docs/adr/018-flags-mark-they-never-order.md)).
- Thin markets price from a trailing clock window and are marked
  `WindowPriced` (POE-252). An empty executing side is served as `NoOffers`
  (POE-281).
- One divine→chaos source: `DivineRateReader`, newest exchange hour with a
  poe.ninja fallback (POE-339, POE-308, POE-307).
- Paged plays are persisted and paged in SQL
  ([ADR-030](../../docs/adr/030-paginated-lists-page-sort-and-filter-in-the-backend.md),
  POE-336). Run cost uses whole execution lots with no lot-size cap
  (`executionRun` in `lot.go`, POE-489).
- Price tiering comes from `internal/price/tier`
  ([ADR-026](../../docs/adr/026-price-tiering-is-one-leaf-package-callers-own-eligibility-and-cutoff.md)).

## Gotchas

- Never import `internal/collector` or `internal/lab`; `boundary_test.go`
  enforces it.
- Raw `VolumeA`/`VolumeB` reads outside this package fail
  `volume_boundary_test.go` (POE-340). Calling `PooledVWAP`,
  `NewestHourVWAP` or `vwapIn` on the divine/chaos pair outside this package
  fails `divine_source_guard_test.go`; use `DivineRateReader`.
- The runner event's `rows` counts rows inserted by that pass, so a replayed
  hour says 0. `Service.HandleEvent` ignores the payload for that reason.
- Cache warmth is an explicit flag; an empty league warms with no plays.
  `Recompute` writes `ReplacePlays` before the cache and leaves both untouched
  on error.
- A Play key contains `|` inside market ids; never parse it.
- `doc.go` predates two changes: plays ARE persisted now
  (`currency_exchange_plays`, ADR-030), and `currency_exchange_markets` has a
  21-day retention policy
  ([ADR-034](../../docs/adr/034-market-data-is-retained-for-21-days.md)).
- The cursor can stall on a gap the feed will never serve; `doc.go`
  "Operations" has the manual fix.
- `itemdata/items.json` is regenerated once per league by
  `scripts/generate-currency-exchange-items.py`; a malformed asset panics at
  init.

## See also

- [Currency Exchange row invariant](../../docs/CURRENCY-EXCHANGE-ROW-INVARIANT.md)
- [Collector endpoints](../../docs/COLLECTOR-ENDPOINTS.md)
- [Analysis cache](../../docs/ANALYSIS-CACHE.md)
- [Icons](../../docs/ICONS.md)
