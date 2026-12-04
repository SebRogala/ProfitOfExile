# internal/device — desktop device identity, roles and entitlements

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Stores desktop app instances in the `devices` table, keyed by a
client-supplied fingerprint, and maps a device role to an update channel and a
list of visible features. It is identity and feature hiding, not
authentication: any client can present a well-formed fingerprint and is
auto-registered. HTTP handling lives in `internal/server/middleware`
(`DeviceMiddleware`) and `internal/server/handlers` (`DeviceMe`,
`DeviceIdentify`).

The nullable `devices.owner_id` column can associate devices with an owner.
Under POE-359, planned behavior lets admins link devices and treats each
unlinked device as its own group. Owner grouping is independent of device
authentication.

## Published surface

- `Device` — the record; attached to the request context by the middleware.
- `Repository`, `NewRepository` — built in `cmd/server` and `cmd/promote`.
  `cmd/promote` uses `GetByPrefix`, `ListIdentified`, `SetRole` and `Stats`.
- `Upserter` (middleware) and `AliasSetter` (`DeviceIdentify`) — narrow
  interfaces the server packages depend on.
- `Entitlements` and the `Role*`, `Channel*`, `Feature*` constants — used by
  `DeviceMe`; `cmd/promote` validates roles against the `Role*` constants.
- `ErrNotFound`, `ErrAmbiguousPrefix` — checked by `cmd/promote`.

## Owner decisions

- POE-203: `GET /api/device/me` returns a role-derived channel and feature
  list; Currency Exchange and Temple joined the role-gated features.
- Temple was later granted to every device (commit b7c37a12, no tracker id).
- Beta, editor and admin get the beta channel and every feature; everything
  else, including unknown roles and no device, gets stable with Temple only
  (`Entitlements`). Release-side effects:
  [DEPLOY.md § Desktop release channels](../../docs/DEPLOY.md#desktop-release-channels).

## Gotchas

- The role constants are the whole vocabulary. Add a role here only;
  `Entitlements` switches on it and `cmd/promote` validates against it. Roles
  are stored verbatim and matched case-sensitively.
- Hidden features ship in every build. The gate controls visibility and update
  channel only (`Entitlements` doc comment).
- `Entitlements` returns a fresh, non-nil slice per call so the handler encodes
  `[]`, never `null`, and callers cannot alter later answers (pinned by
  `entitlements_test.go`).
- `Upsert` keeps the stored `app_version` when the header is empty
  (`COALESCE`, `nilIfEmpty`).
- `GetByPrefix` matches with `LEFT(fingerprint, LENGTH($1)) = $1`, not `LIKE`,
  so `%` and `_` in input are not wildcards.
- No method sets `banned`; bans are applied by hand in SQL and reach a running
  server within one middleware cache TTL (see `deviceCacheTTL` in
  `internal/server/middleware/device.go`).
- `Stats` activity buckets are exclusive: 8h, 8–24h, 24h–7d.
- `List` and `Lister` have no caller outside this package at this checkout;
  their comments name an admin devices handler that does not exist.

## See also

- [docs/DEPLOY.md § Desktop release channels](../../docs/DEPLOY.md#desktop-release-channels)
