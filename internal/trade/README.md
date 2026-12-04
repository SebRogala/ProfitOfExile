# internal/trade — server GGG trade gate, cache and lookup store

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Runs the server's own GGG trade lookups (search, then fetch) behind one
upstream rate limiter, holds the results in a league-bound LRU cache, and
persists them to `trade_lookups`. It also owns the shared trade result types,
market-health signals and trade-site URLs that the analyses and handlers read.
It is not the desktop's per-user trade client (that lives in
`desktop/src-tauri/src/trade/`), and it does not resolve a final gem price: that
is `internal/price/resolve`, fed through `Observations`.

## Published surface

- Lookup data: `TradeLookupResult`, `TradeListingDetail`, `TradeSignals`,
  `SellerCounts`, `CacheKey`, `BuildResult`, `ComputeSignals`,
  `ClassifySellerConcentration`, `NormalizeToChaos`. Read by
  `internal/lab` (analyzer, gem features), `internal/server/handlers`
  (analysis, collective, trade) and `cmd/backtest`.
- Cache: `TradeCache` via `NewTradeCache` and `For`. Built in `cmd/server` and
  `cmd/backtest`; read by `internal/lab` and the handlers.
- Gate: `TradeConfig`, `NewRateLimiter`, `NewClient`, `NewGate`, `Gate`,
  `GateRequest`, `GateResponse`. Wired in `cmd/server/main.go`; submitted to by
  `internal/server/handlers/trade.go`.
- Background refresh: `BackgroundRefresh` and `FixedTargetScheduler`, driven by
  `cmd/server/trade_scheduler.go` together with `price/book.Scheduler`.
- Fixed targets: `FixedTargets` and the `FixedTarget*` constants, read by the
  Font lens handler; `LookupFixedTarget` is the gate's registry check.
- Persistence: `Repository` (`InsertTradeLookup`, `LatestLookups`,
  `LookupsAsOf`, `ObservationsAsOf`, `KnownGem`), used by `cmd/server`.
- Price-engine adapter: `Observations` (called from
  `cmd/server/trade_scheduler.go` to feed `price/book`), filtered by
  `ListingsInMarket`.
- `UsableQuote` (Font lens), `TradeSearchURL`, `LeagueFromTradeURL`.

## Owner decisions

- ADR-027: trade is the primary gem price and poe.ninja the fallback. Its
  amendment N = 3 (POE-302) makes `medianTop3` the trade price;
  `UsableQuoteMaxAge` keeps ADR-027's 24 h usability for the Font lens quote.
- ADR-032 (POE-307): `Observations` hands the resolver native amounts only and
  never reads the stored converted columns. `ListingsInMarket` mirrors the
  search's market definition in `buildSearchQuery` (interim rule, POE-295 Q6).
- POE-297: the gate's restriction policy. 401, 403 and 429 pause both pools;
  other 4xx stay request-specific until five arrive within ten minutes. These
  numbers are server policy, not GGG-published limits.
- POE-329: the closed fixed-target registry (the Facetor's Lens craft outcome
  and its support feeder), its 30-minute refresh age (`FixedTargetMinAge`) and its exemption
  from LRU eviction.
- POE-309: background refresh runs from snapshot demand through
  `BackgroundRefresh`; the gate stays the only HTTP worker.
- POE-394 and POE-531: sellers are counted at fetch and never stored; only
  `unique_accounts` persists. THIN is a separate class from MONOPOLY.
- POE-385: the client sends the `internal/useragent` server User-Agent.
- POE-425 and POE-523: every trade URL path-escapes the league through one
  helper in `tradeurl.go`.
- POE-424 and POE-429: the JSON vectors in `testdata/` are shared fixtures.
  The desktop (Rust and TypeScript) and the frontend tests read them too.

## Gotchas

- A `TradeCache` is bound to one league for life. Access it through `For`,
  which panics on any other league (ADR-009).
- `trade.RateLimiter` limits our calls to GGG. It is unrelated to
  `internal/ratelimit`, which limits inbound device writes.
- Restrictions apply to the whole limiter: search and fetch share one IP
  (`RateLimiter.ObserveResponse`).
- An empty search still caches a fresh, empty result. Failing it instead made
  the refresher re-pick the same key every tick (`Gate.process`).
- A failed lookup keeps the previous quote. `TradeCache.RecordFailure` only
  delays reselection, and that state is process-local.
- Fixed targets are never evicted, so the cache can exceed its capacity by the
  registry size (`evictOldest`).
- The gate persists on the `Run` context in the background; a cancelled
  service context writes no row (`completeLookup`).
- Search query semantics (`type` versus `term`, `securable`, diacritic folding)
  are documented in `buildSearchQuery`. Changing the market there means
  changing `ListingsInMarket` too.
- Stored rows have no `topSellerListings`. Warmed rows fall back to
  ceil(listings / sellers) in `ClassifySellerConcentration`.
- `SubmitRefresh`, `SubmitFixedTargetRefresh` and `TradeCache.OldestStale` have
  no production caller at this commit. `HighChan` and `LowChan` are for tests.

## See also

- [Trade and Market Data Lifecycles](../../docs/TRADE-LIFECYCLE.md)
- [GGG trade API research](../../docs/RESEARCH-poe-trade-api.md)
- [ADR-027](../../docs/adr/027-trade-is-the-primary-gem-price-poe-ninja-is-the-fallback.md),
  [ADR-032](../../docs/adr/032-one-price-engine-key-per-market-resolver-and-book.md)
