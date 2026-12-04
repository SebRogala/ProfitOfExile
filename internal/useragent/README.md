# internal/useragent — server User-Agent for GGG requests

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Builds the User-Agent the server and collector send to GGG, and resolves the
build revision that string carries. It does not cover the desktop app, whose
User-Agent lives in Rust, and it does not set headers on poe.ninja requests.

## Published surface

- `Server` — the full `ProfitOfExile-server/<rev> (contact: …)` string. Used by
  `internal/trade` (trade client) and `internal/exchange` (Currency Exchange
  client).
- `Revision` — the revision resolver alone. Used by
  `internal/server/handlers` (`Health`), which passes its ldflags stamp
  `handlers.Version`.

## Owner decisions

- POE-385: the server sends an honest, identifiable ProfitOfExile-server
  User-Agent with a contact to GGG.
- POE-384 / POE-385: [TRADE-LIFECYCLE.md § GGG policy](../../docs/TRADE-LIFECYCLE.md#ggg-policy)
  is the normative source for the format and the per-surface table. Change the
  doc and this package together.
- No `OAuth` prefix: the project holds no registered GGG OAuth client (same
  section).

## Gotchas

- Resolution order is `SOURCE_COMMIT`, then the caller's build stamp, then Go
  VCS `vcs.revision`, then `unknown` (`resolveRevision`). Empty values and the
  placeholders `dev`, `HEAD`, `unknown` are skipped case-insensitively
  (`usableRevision`), so a default `GIT_SHA=dev` build arg never reaches GGG.
- `Server` passes no build stamp, so the outbound clients never see
  `handlers.Version`; only `/api/health` does.
- The User-Agent cuts the revision to 12 characters (`format`); `/api/health`
  reports it uncut. The dirty-tree flag is never reported.
- The desktop User-Agent is a separate constant (`TRADE_USER_AGENT` in
  `desktop/src-tauri/src/trade/client.rs`); a contact change must touch both.

## See also

- [docs/TRADE-LIFECYCLE.md § GGG policy](../../docs/TRADE-LIFECYCLE.md#ggg-policy)
