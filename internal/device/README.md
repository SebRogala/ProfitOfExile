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
`DeviceIdentify`, `DeviceBeta`).

The nullable `devices.owner_id` column can associate devices with an owner.
Players and admins can link devices under one owner. Boss loot uses one run
sequence per group and treats each unlinked device as its own group.

## Link devices

Players issue a single-use code and redeem it from their other device. See the
[device linking API](../server/README.md#device-linking).

Run `promote link <prefix>...` to preview how runs across the entire owner
group would be renumbered by date. The preview flags likely duplicates and
leaves devices, runs, owners, and the owner ID sequence untouched.

Run `promote link --apply <prefix>...` to link the devices and renumber
the whole group in one transaction. Both modes refuse devices that
already belong to different owners. If ownership changes during lock
acquisition, the command restarts the transaction once. Re-run the
command if ownership changes again or PostgreSQL reports a deadlock.
Unlinking is deferred.

Import historical boss loot before linking. See the
[importer prerequisites](../../cmd/boss-loot-import/README.md).

## Published surface

- `Device` — the record; attached to the request context by the middleware.
- `Repository`, `NewRepository` — built in `cmd/server` and `cmd/promote`.
  `cmd/promote` uses `GetByPrefix`, `ListIdentified`, `SetRole` and `Stats`.
- `ResolveOwner` checks the named devices and returns the prospective owner
  and complete group in the caller's read-committed transaction. It locks
  owners before devices and rechecks ownership before any assignment.
  `LinkOwner` uses that resolution to assign the devices in the same transaction.
- `bossloot.RenumberGroup` applies the whole group's run sequence in that transaction.
- `IssueLinkCode`, `ConsumeLinkCode`, `CheckLink` and `GroupDevices` support
  self-linking and the caller's group lookup.
- `Upserter` (middleware) and `AliasSetter` (`DeviceIdentify`) — narrow
  interfaces the server packages depend on.
- `Entitlements` and the `Role*`, `Channel*`, `Feature*` constants — used by
  `DeviceMe`; `cmd/promote` validates roles against the `Role*` constants.
- `ErrNotFound`, `ErrAmbiguousPrefix` — prefix lookup errors.
  `ErrOwnerConflict` covers missing devices or conflicting owners during linking.

## Self-serve beta access

`POST /api/device/beta` accepts `{"beta": true}` to enable beta access or
`{"beta": false}` to disable it. `X-Device-ID` identifies the device without
authenticating ownership. The database limits the write to an unbanned device
with a registered alias and a `user` or `beta` role.

The response contains the stored role, alias, channel and features.
`GET /api/device/me` can show the previous role until the middleware cache refreshes.
The POST returns 403 when registration is required and 409 for roles outside
`user` and `beta`. If eligibility changes during the request, retry the 409
that reports the eligibility change.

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
