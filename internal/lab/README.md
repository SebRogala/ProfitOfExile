# internal/lab — gem-farming analysis, its caches and lab records

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

`internal/lab` turns stored gem snapshots and trade data into the lab analyses
the server serves: transfigure, Divine Font, Dedication, double-corruption,
quality, and the V2 classification/features/signals pipeline. It also holds the
in-memory `Cache` the handlers serve from, and the repositories for daily lab
layouts, desktop-reported lab runs and Font sessions. It is not a collector
(`cmd/collector` never imports it) and not a price tiering library: tiering
lives in `internal/price/tier` (ADR-026). `internal/exchange` must not import it
(`forbiddenImports` in `internal/exchange/boundary_test.go`).

## Published surface

Importers: `cmd/server`, `internal/server`, `internal/server/handlers`, and the
offline tools `cmd/run-v2`, `cmd/backtest`, `cmd/optimize`. Groups by area:

- **Wiring and tick chain** (`cmd/server`, `internal/server`, `cmd/run-v2`):
  `NewRepository`/`Repository`, `NewAnalyzer`/`Analyzer` with its `Run*` methods
  and `RecomputeLatestV2`, `NewCache`/`Cache`, `NewThrottler`/`Throttler`,
  `LoadEvidenceHolds`, `RefreshOfferingTimings`, `GemPricePolicy`,
  `RankingInputGemSnapshots` (published through `Cache.Rankings`).
- **Cache reads** (`internal/server/handlers`): `Cache.For` then the per-field
  accessors; `Cache.Rankings` (`RankingAnswers`); `NewExceptionalSupportCache`.
- **Collective and trend queries** (`handlers/collective.go`,
  `collective_query.go`, `trend_query.go`, `analysis.go`): `QueryCollective`,
  `CollectiveQuery`, `DedicationCollectiveQuery`, `CollectivePage`,
  `CollectiveSort*`, `BuildCompareResults`, `BuildDedicationCompareResults`,
  `CompareResult`, `QueryTrend`, `TrendQuery`, `QueryError`, the
  `CollectiveSparklineKey`/`CollectiveBaseKey`/`TrendGemKey` keys,
  `TierActionFor`, `LiquidityTierFor`.
- **Corpus filters and variants**: `FilterTransfigure`, `FilterGemSignals`,
  `FilterFont`, `FilterDedicationVariant`, `DedicationVariants`,
  `DefaultDedicationVariant`, `IsDedicationVariant`, `DoubleCorruptVariants`,
  `IsDoubleCorruptVariant`, `ExtractBaseName`.
- **Result types**: `TransfigureResult`, `FontResult`, `BestFontCell`,
  `FontModes`, `DedicationResult`, `DedicationPools`, `DoubleCorruptResult`,
  `QualityResult`, `GemFeature`, `GemSignal`, `MarketContext`,
  `TierBoundaries`, `TierPoolInfo`, `JackpotGemInfo`, `LowConfidenceGemInfo`,
  `OfferingTiming`, `LensCraftEV`, `ExceptionalSupport*`.
- **Sparklines and signal history**: `SparklinePoint`, `SparklineWindowHours`,
  `TrimSparkline`, `CachedSparklines`, `SignalHistoryKey`,
  `LoadSignalHistoryBulk`, `SignalHistoryBulkSource`, `SignalChange`.
- **Trade demand** (`cmd/server/trade_scheduler.go`): `BuildTradeDemand`,
  `GemPrice`.
- **Lab layouts** (`cmd/server` builds `NewLayoutRepository`;
  `handlers/layout.go` calls `GetLayout`, `SaveLayout`, `EditLayout`):
  `ErrLayoutNotFound`, `LabLayout`, `ValidateLayout`, `SanitizeLayout`, `SetSecretPassage`, `RelabelExits`.
- **Lab runs and Font sessions** (`handlers/lab_runs.go`,
  `handlers/font_session.go`, `cmd/server/router_deps.go`):
  `NewLabRunRepository`, `NewFontSessionRepository`, `LabRun`, `FontSession`,
  `FontRound`, and the staged `LabRunStoreError`/`FontSessionStoreError` types.
- **Offline calibration** (`cmd/backtest`, `cmd/optimize`):
  `ComputeGemClassification`, `ComputeMarketContext`, `ComputeGemFeatures`,
  `ComputeGemSignals`, `LoadTierInputs`, `PrecomputeMarketDepth`,
  `NormalizeHistoryDepthGated`, `SweepV2`, `ValidateDefaults`,
  `ValidateSellability`, `SignalConfig`/`DefaultSignalConfig`.

## Owner decisions

- Tiering is called, not owned: Lab's cutoff is `labTierCutoffChaos`, Lab's
  legacy POE-134 parameter (ADR-026; read in the gem feature filter, POE-494).
- Prices go through the ADR-032 engine: `GemPricePolicy` (thin-sample rule,
  POE-310 decision 2026-10-25; `labThinSampleCount` from POE-296),
  `GemEvidencePolicy` with capped twelve-hour evidence holds (POE-404), and the
  Font coverage floor `fontCoverageFloorShare` (Desk poe403-font-coverage-1125).
- Font and Dedication serve UNRATED pool states (POE-406) and one global Font
  BEST with coverage (POE-405).
- Exceptional-support prices are poe.ninja-only, apart from ADR-027's
  trade-first gem price (`ExceptionalSupportSource`; POE-328, POE-474).
- Gem eligibility is one source of truth in `eligibility.go` (POE-142); the
  Heist-only rule lives in `internal/gemrule` (POE-428); colours come from
  `gem_colors` (ADR-006).
- Collective rankings are paged, sorted and filtered in SQL (ADR-030, POE-336).
- Double-corruption EV runs in the tick chain and breaks no-winner Font ties
  (POE-125); its destroy chance is provisional (POE-378).
- Every repository read is league-scoped (ADR-009); market reads respect the
  21-day retention (ADR-034, POE-399).

## Gotchas

- `Cache.For` is a tenancy assertion that panics on a league mismatch, and an
  empty value is not a cold cache: follow the cache-state contract at the top
  of `cache.go` (POE-144, POE-152, POE-158) and
  [ANALYSIS-CACHE.md](../../docs/ANALYSIS-CACHE.md).
- Stored cache slices and maps are immutable; build outside the lock and assign
  whole. `RunV2` runs twice per snapshot, so its cache writes must be idempotent.
- `RunV2` → `RunFont` → `RunDedication` must run serially: Font and Dedication
  read `GemFeatures` from the cache.
- `RankingAnswers` and `ExceptionalSupportCache` share one in-flight load and
  cancel it when the last waiter leaves; every fill is bounded by one deadline
  (POE-410). A writer in another process (`cmd/run-v2`) publishes no revision.
- Room PATCHes go through `EditLayout`, which reads the row `FOR UPDATE`;
  read-modify-write outside it loses concurrent edits (POE-533).
- `SetSecretPassage` pairs exactly two marked rooms when no C exit exists, and
  clearing a mark removes both directions of its C exit (POE-538).
- Vaal gems are a Dedication input, never an output; colourless is `WHITE`, not
  empty; " of " in a name does not make a gem transfigured
  (`FilterGemDictionary`), though `BuildDedicationCompareResults` still uses the
  bare substring test. See [GAME-FACTS.md](../../docs/GAME-FACTS.md#dedication-craft-rules).
- Vaal counterpart names are read from market rows (`buildVaalIdentityIndex`),
  not derived.
- Tier glosses on the clients are checked against the tier constants by
  `tier_gloss_test.go` (POE-520).

## See also

- [Analysis cache guide](../../docs/ANALYSIS-CACHE.md) — topology, tick chain,
  rankings, sparklines, seed-once fields, rollover.
- [Game facts](../../docs/GAME-FACTS.md) — Divine Font and Dedication rules,
  the unsourced double-corruption destroy chance.
- [ADR-026](../../docs/adr/026-price-tiering-is-one-leaf-package-callers-own-eligibility-and-cutoff.md),
  [ADR-030](../../docs/adr/030-paginated-lists-page-sort-and-filter-in-the-backend.md),
  [ADR-032](../../docs/adr/032-one-price-engine-key-per-market-resolver-and-book.md).
- [Device data retention](../../docs/DATA-RETENTION.md) — `lab_runs` and
  `font_sessions`.
