# internal/mercure — Mercure publish, JWT signing and topic names

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Holds the one HS256 Mercure JWT signer, the HTTP publisher to the hub, and the
shared topic constants. It does not subscribe: the server's SSE subscriber is
`MercureSubscriber` in `internal/server`, and the browser token endpoint is
`MercureToken` in `internal/server/handlers`.

## Published surface

Importers: `cmd/server`, `cmd/collector`, `cmd/recalculate`,
`internal/collector`, `internal/lab`, `internal/temple`, `internal/trade`,
`internal/server`, `internal/server/handlers`.

- `Publisher` (interface) and `HubPublisher` — injected publisher, e.g.
  `RouterConfig.LayoutPublisher`.
- `PublishMercureEvent` — direct publish with URL and secret; the most used
  entry point.
- `SignJWT` — the signer for subscriber tokens (`internal/server` and
  `internal/server/handlers`) and for the publisher's own token.
- Topic constants in `topics.go`: league, analysis, trade results, lab layout,
  desktop pair, collector gems/currency/fragments, trade tick, admin recompute.

## Owner decisions

- POE-426: one HS256 signer (`SignJWT`) and one home for topic constants
  (`topics.go`) instead of per-package copies.
- POE-433: the server's recompute runtime (`cmd/server/recompute_runtime.go`)
  reads its subscribed topics from this package.
- POE-118 (tracker): Mercure lifecycle contract. Notifications can be lost or
  duplicated; consumers reconcile against database/API revisions
  ([TRADE-LIFECYCLE.md § 8](../../docs/TRADE-LIFECYCLE.md#8-mercure-lifecycle)).

## Gotchas

- `PublishMercureEvent` returns nil without sending when the hub URL or secret
  is empty. A missing env var looks like success.
- Publish errors are returned but callers treat them as non-fatal: the data
  was already stored (`PublishMercureEvent` doc comment).
- `exchange.UpdatedTopic` and `harvest.UpdatedTopic` are not in `topics.go`;
  they stay in `internal/exchange` and `internal/harvest`.
- A new topic the browser must hear also needs adding to the subscriber claim
  list in `signSubscriberToken` (`internal/server/handlers/mercure.go`), or the
  hub rejects the browser subscription.
- `SignJWT` output is pinned byte-for-byte by
  `TestKeepCritical_SignJWTMatchesBaseTokenBytes` (`jwt_test.go`). Claim-order
  or encoding changes break it on purpose.
- Each publish signs a fresh 60 s token and reuses one shared `http.Client`
  with a 5 s timeout (`mercureClient`).

## See also

- [docs/TRADE-LIFECYCLE.md § 8 Mercure lifecycle](../../docs/TRADE-LIFECYCLE.md#8-mercure-lifecycle)
