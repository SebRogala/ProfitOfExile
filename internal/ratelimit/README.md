# internal/ratelimit — per-device write limiter

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Holds `RateLimiter`, an in-memory token bucket keyed by device that bounds how
many write requests one desktop device can send. It is not the limiter for our
outbound GGG trade calls; that is `trade.RateLimiter` in `internal/trade`.

## Published surface

- `NewRateLimiter` and `RateLimiter.Allow`. Built in
  `cmd/server/router_deps.go`, threaded through `internal/server/server.go`,
  and spent by `allowDeviceWrite` in
  `internal/server/handlers/mercenary.go`, which the boss-loot handlers also
  call.

## Owner decisions

- POE-317: the limiter moved out of `internal/mercenary` into this package so
  boss-loot writes can use it too. Boss loot gets its own instance and budget;
  both merc writes (template upload and tombstone) share one instance, so a
  device that spent its budget on uploads gets no free tombstones
  (`newRouterDeps`).

## Gotchas

- The state is per process. Replicating the server multiplies the budget by
  the replica count (`RateLimiter` doc comment).
- When the device map is full and no bucket is idle, a new device is refused
  rather than admitted. This keeps memory bounded under a spoofed-fingerprint
  flood (`Allow`).
- For a device out of budget, `Allow`'s wait already adds one second; the
  handler truncates it to whole seconds, at least 1, for `Retry-After`
  (`allowDeviceWrite`).
- A nil limiter means unlimited in `allowDeviceWrite`.
