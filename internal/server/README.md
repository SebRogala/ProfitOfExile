# internal/server — HTTP router, handlers, middleware and Mercure subscriber

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

The server's HTTP transport: the chi router (`NewRouter`), its middleware
stack, every `/api` handler, the SPA static fallback, pprof mounting, and the
server-side Mercure SSE subscriber with its league guard. Business logic
belongs in the owning feature package (`internal/lab`, `internal/trade`,
`internal/exchange`, ...), not here (ADR-008). Process wiring lives in
`cmd/server`.

## Published surface

Only `cmd/server` imports the root package:

- `NewRouter`, `RouterConfig` — build the handler; a nil dependency in
  `RouterConfig` usually leaves its routes unregistered.
- `NewMercureSubscriber`, `MercureEvent` — the reconnecting SSE subscriber.
- `NewLeagueEventGuard`, `LeagueEventGuard` — admit only events stamped with
  the process league and revision.
- `HandleTradeTick` — validate a trade-tick payload, then run the tick.
- `BuildIconSets`, `DefaultIconCacheDir` — icon registry for `RouterConfig.IconSets`.

### handlers

One constructor per route, registered in `NewRouter`. `cmd/server` also uses
`NewBossLoot` and its `DefaultBossLoot*` limits, `NewMercCorpusCache` with
`DefaultMercCorpusTTL`, and `NopPinger`. `Version` is set by ldflags in the
`Dockerfile` (`GIT_SHA`) and reported by `/api/health`.

### middleware

`AccessLog` (one structured line per request) and `DeviceMiddleware` with
`DeviceFromContext`. Handlers that need a device read it through
`DeviceFromContext`.

## Device linking

- `POST /api/device/link-code` issues a single-use code with its expiry.
  Reissuing replaces the previous code. Codes expire after 10 minutes.
- `POST /api/device/link` accepts a code and an `apply` boolean. Preview rolls back
  the transaction and keeps the code. Apply consumes it and links the devices.
  The response reports run counts and flags likely duplicates by their new numbers.
  All runs are kept. A joiner in a different owner group receives `already_linked`.
- `GET /api/device/group` returns the caller's group in first-seen order.
  Each entry contains an alias and a flag for the calling device.

Both POST routes share a per-device budget of 10 requests per 10 minutes.
Preview and apply also share a process-wide budget of 300 per 10 minutes.
Exhaustion returns 429 with `Retry-After`.

## Owner decisions

- ADR-008: HTTP transport stays in `internal/server`; behavior stays in its
  feature package.
- ADR-009: one league scope fixed at boot (`RouterConfig.League`); every scoped
  handler reads and writes under it. Per-request league selection is not
  implemented (POE-121).
- POE-150, POE-157: the `/api/snapshots/*` export family was removed. Do not
  re-add an HTTP data export; prod data moves over SSH (comment in `NewRouter`).
- Admin operations such as recalculation are CLI binaries that publish Mercure
  events, never HTTP routes (comment in `NewRouter`).
- POE-155: `AccessLog` replaced chi's text logger; pprof is unauthenticated in
  DevMode, token-gated by `POE_PPROF_TOKEN` elsewhere, absent otherwise
  (`mountPprof`).
- POE-152: a 20 s request deadline turns pool exhaustion into a logged 504
  instead of a silent hang (comment on `middleware.Timeout` in `NewRouter`).
- POE-159: `DeviceMiddleware` resolves devices through a per-process TTL cache
  (`deviceCache`) so a warm device costs no pool acquire.
- POE-118 / ADR-009: `WriterContext` stops router-started writers; a lost
  process fence degrades `/api/health` to 503 (`RouterConfig.FenceChecker`).
- ADR-012: icons are served from a pre-seeded cache; an ephemeral cache dir in
  production is a permanent 502 (`DefaultIconCacheDir`).
- ADR-030: paged lists page, sort and filter in the backend
  (`CurrencyExchangePlaysPaged`, collective handlers).
- POE-203: `/api/device/me` answers channel and features from the device role
  (`DeviceMe`, `device.Entitlements`).
- POE-533: room PATCHes run inside `LayoutRepository.EditLayout` under a layout
  row lock (`PatchRoom`).

## Gotchas

- Some routes are registered unconditionally and treat a nil dependency as
  cold or anonymous: currency-exchange plays and divine rate, `/api/harvest`,
  `/api/device/me`, `/api/mercure/token`.
- `RouterConfig.LayoutPublisher` must be an untyped nil when the hub is not
  configured; a typed nil `*mercure.HubPublisher` passes the nil check in
  `publishLayoutEvent` and is then dereferenced.
- The 20 s request deadline and pprof `seconds` must stay below the 30 s
  `WriteTimeout` in `cmd/server`, or the response cannot be written.
- `DeviceMiddleware` is identity, not authentication. It fails open on a DB
  error (no device attached), returns 400 on a malformed `X-Device-ID` and 403
  for a banned device. A ban reaches a warm device only after
  `deviceCacheTTL`.
- Unknown `/api` paths get the JSON 404 (`APINotFound`) via `r.NotFound`, not a
  wildcard route, so unsupported methods still get 405.
- The SPA fallback is not `index.html`, which is the prerendered landing page
  (`spaFallback` in `static.go`).
- The hub's SSE frames carry no `event:` line; the subscriber takes the topic
  from a `topic` field in the JSON payload (`MercureSubscriber.connect`).
- `LeagueEventGuard` rejects events missing the league or revision stamp; an
  unstamped legacy event is never trusted as current.
- Contribution handlers map league admission to 400 `league_absent`, 409
  `league_mismatch` or 503 (`admitLeague`).
- A topic the browser must hear needs adding to `signSubscriberToken` in
  `handlers/mercure.go`.

## See also

- [docs/ANALYSIS-CACHE.md](../../docs/ANALYSIS-CACHE.md) — how analysis handlers read `lab.Cache`
- [docs/TRADE-LIFECYCLE.md](../../docs/TRADE-LIFECYCLE.md) — trade routes and Mercure lifecycle
- [docs/ICONS.md](../../docs/ICONS.md) — icon routes and cache
- [docs/adr/008-current-go-package-architecture.md](../../docs/adr/008-current-go-package-architecture.md)
- [docs/adr/009-league-scoped-repository-convention.md](../../docs/adr/009-league-scoped-repository-convention.md)
