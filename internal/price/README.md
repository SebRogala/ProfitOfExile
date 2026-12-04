# internal/price — price engine leaf packages

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

An umbrella for small price packages that several markets share. It holds no
Go code itself; each subpackage below is its own import. The umbrella keeps
price tiers apart from other "tier" concepts such as temple room tiers
(ADR-026). Feature logic (Lab, Exchange, Harvest) stays in its own package and
passes its policy in; these packages own no eligibility rules.

## Published surface

### resolve

Market keys and the pure price resolver. `Key`, `GemKey`, `CurrencyKey` and
`NormalizeVariant` are used across `internal/lab`, `internal/trade`,
`internal/server/handlers` and `cmd/server`. `Observation`, `Money`, `Source*`,
`Policy` and `Rate` carry evidence into `Resolve`, which only `book` calls.

### book

`Book` (`New`, `Seed`, `SetRate`, `Get`, `Observe`) holds one league's
resolved prices in memory. `Scheduler` and `Demand` order background trade
revisits. Both are built in `cmd/server` (`recompute_runtime.go`,
`trade_scheduler.go`); `internal/lab/trade_demand.go` produces the `Demand`
set.

### evidence

`Grade`, `Depth`, `Hold`, `Policy` and the `Solid`/`Thin`/`None` grades.
Used only by `internal/lab` (classification, evidence holds, Font, price
policy, transfigure).

### gemcolor

`Resolver` (`NewResolver`, `NewResolverFromMap`, `Resolve`,
`UpsertDiscoveries`, `UnresolvedGems`) and `Color` map gem names to
RED/GREEN/BLUE/WHITE from `gem_colors`. Used by `cmd/collector` and
`internal/collector`.

### tier

`Classify`, `LowConfidence`, `Of`, `Item`, `Policy`, `Boundaries` and the tier
name constants. Used by `internal/lab` (classification, transfigure, Font,
Dedication, double-corrupt and the V2 types), `internal/harvest/tiers.go` and `internal/server/trade_tick.go`.

## Owner decisions

- ADR-026: tiering is one stdlib-only leaf; callers own eligibility and
  cutoff. The zero `tier.Policy` applies no cutoff (see also ADR-017).
- ADR-032 (POE-307, POE-308): one key per market, a pure resolver, and a
  per-league book. A trade observation with a convertible listing wins however
  old; prices are never scaled by age or confidence. N = 3, the thin sample
  and the disagreement ratios are owner-locked values held in caller policy.
- ADR-032 § Evidence gate (POE-403, provisional; built in POE-404): the
  SOLID/THIN/NONE floors and the 12 h sold-through hold. Floor values live in
  `lab.GemEvidencePolicy()`, not in `evidence`.
- POE-309: `book.Scheduler` is the demand queue for background trade
  revisits.
- POE-406: Lab opts into `tier.Policy.RatioLadder` (top-five anchored ladder,
  HIGH clamped against the previous snapshot) and `MinConfident`, which
  yields UNRATED below the confident-group minimum. POE-405 shares
  `tier.MinTopItems` with the Font analysis.
- POE-520: `tier.GlossRatios` exposes the ratios that client tier glosses
  restate; `internal/lab/tier_gloss_test.go` pins them.
- ADR-006: gem colours are a database-backed table with an in-memory resolver;
  discoveries insert with ON CONFLICT DO NOTHING and never overwrite.

## Gotchas

- `resolve`, `book` and `tier` each have a `boundary_test.go` that limits
  imports (stdlib; `book` may also import `internal/league` and `resolve`).
  Never import a caller from these packages.
- The book is seeded and its rate kept current, but no handler or analyzer
  reads it yet; served prices still come from the older path until POE-310
  (ADR-032 § The book is the service).
- Observations carry native amounts only. Divine converts at resolve time,
  rounded like `trade.NormalizeToChaos`. `MedianCheapest` and the trade code
  test against the same `internal/trade/testdata/trade-price-vectors.json`.
- `resolve.isThin` reads an unknown ninja sample as not thin, while
  `evidence.Grade` reads it as not Solid. Both are deliberate (ADR-032).
- `NormalizeVariant` strips `/0` because the database stores zero-quality
  variants without it; its TODO waits on POE-52.
- `gemcolor.Resolve` records misses; callers must check `UnresolvedGems`
  after a batch. `UpsertDiscoveries` errors on a resolver built from a map.
- `tier.Item.Gated` keeps the row but removes it from TOP and boundaries;
  `Held` skips only the depth-based low-confidence flag.

## See also

- [ADR-026](../../docs/adr/026-price-tiering-is-one-leaf-package-callers-own-eligibility-and-cutoff.md),
  [ADR-032](../../docs/adr/032-one-price-engine-key-per-market-resolver-and-book.md),
  [ADR-006](../../docs/adr/006-gem-colors-database-backed-upsert-lookup-table-with-in-memory-resolver.md)
- [Trade and Market Data Lifecycles](../../docs/TRADE-LIFECYCLE.md)
