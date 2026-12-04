# internal/collector — poe.ninja ingest: fetch, store, notify

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Pulls poe.ninja market feeds (gems, currency, fragments and seven item-overview
categories), stores each response as an hourly snapshot in the league-scoped
snapshot hypertables, and publishes one Mercure event per stored snapshot. It
runs inside `cmd/collector`. It does no analysis and no market filtering, and
it is not the currency-exchange ingest, which lives in `internal/exchange`.

## Published surface

- `NewScheduler` with `EndpointConfig`, `FetchFunc`, `StoreFunc`,
  `DefaultNinjaConfig`, `ParseEndpointOverrides`, `MergeEndpointConfig`:
  `cmd/collector` builds and runs the endpoint loops.
- `NewNinjaFetcher`, `NewRepository`, `FetchResult`, the snapshot types and the
  `EndpointNinja*` names and `ItemEndpoints` list: wired in `cmd/collector`.
- `StampScope`: every collector-side Mercure publish, including the exchange
  publishers in `cmd/collector` and `cmd/server`.
- `EndpointTopic`: the topic a stored endpoint publishes under. Tests in
  `cmd/server` and `internal/temple` pin their subscriptions and feeds against
  it and `ItemEndpoints`.

## Owner decisions

- POE-24: a Mercure event after each store drives the server pipeline. The
  event carries the `inserted` count so subscribers can skip analysis when
  nothing new arrived (`postCollect`).
- POE-121: the collector is fenced to one runtime league and stamps that
  league on every event (`StampScope`); the server's `LeagueEventGuard` drops
  mismatched or unstamped events.
- POE-254: temple, vial and unique feeds come from the item-overview
  categories in `ItemEndpoints`, which carry their own topic suffix so name and
  topic cannot drift.
- POE-296: the gem sample count and empty-sparkline flag are stored in nullable
  `gem_snapshots` columns.
- POE-428: the Heist-only gem rule is read from `internal/gemrule`, not
  restated here. POE-426 / POE-433: topic names come from `internal/mercure`.
- POE-155: each store logs its duration, because the gem snapshot write burst
  competes with the server for the same pooled connections.

## Gotchas

- `FetchResult` is a tagged union: not-modified, or exactly one data slice.
  Call `Validate` at every construction site.
- Endpoints sharing a source share a semaphore of 3 concurrent requests
  (`perSourceSemaphoreCapacity`), to avoid upstream rate limits.
- On 304 the sleep follows the `Age` header; with no `Age` header it falls back
  to brief polling, then `FallbackInterval` (`fetchAndStore`, pinned by the
  POE-110 log-capture tests).
- The startup staleness check fetches at once on error; a failed store then
  retries at `MinSleep`, so a permanent DB error loops at `MinSleep` until
  fixed (`checkStaleness`, `fetchAndStore`).
- Inserts use `ON CONFLICT DO NOTHING` and return rows actually inserted.
  Item lines without a numeric id are dropped with a warning, or a batch would
  collapse to one row (`convertItemLines`).
- A Mercure publish failure is logged at warn and not retried.
- `internal/server/handlers` and `internal/exchange` must not import this
  package; their `boundary_test.go` files enforce it.

## See also

- [docs/COLLECTOR-ENDPOINTS.md](../../docs/COLLECTOR-ENDPOINTS.md) — adding an endpoint end to end.
