# internal/mercenary — Shared merc support-icon template pool

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Owns the shared pool of mercenary support-icon templates (POE-200, epic
POE-165). The desktop learns a support family's icon by hover and uploads a
24x24 RGB signature; this package decides what the pool accepts (dedupe, cap,
cross-family conflict, tombstone) and stores it in `merc_icon_templates`, so
one device's hover serves every device. HTTP transport lives in
`internal/server/handlers/mercenary.go`; the desktop merc reader is not here.

## Published surface

- `internal/server/handlers/mercenary.go` (the three
  `/api/desktop/merc-templates` routes): `Repository` (`Accept`, `Corpus`,
  `Tombstone`), `NewKey`, `ParseKey`, `Key`, `Candidate`, `AcceptResult`,
  `Conflict`, `Corpus`, `DecodeSignature`, `EncodeSignature`, `SigBytes`,
  `SupportedFormatVersion`, `DedupeThreshold`, `MaxTemplatesPerUpload`,
  `KnownFamilyCount`, `ErrUnknownFamily`.
- `cmd/server/router_deps.go`: `NewRepository`, and `DefaultUploadBudget`,
  `DefaultUploadWindow`, `DefaultRateLimitDevices` to size the device limiter
  in `internal/ratelimit`.

## Owner decisions

- Signature format 2 is 1728 bytes of RGB over a disc mask with the tier
  badge masked out; format 1 was dropped because the shared frame made
  different families correlate at 0.97-0.99 (POE-207). Any change to the
  geometry is a new version and starts an empty pool.
- One art may not be pooled under two families; one advisory lock per format
  version covers the whole pool (POE-210, `lockPoolSQL`).
- Family aliases fold display names into one family, for example Increased
  AoE into AoE (POE-211).
- The upload and tombstone writes share one `internal/ratelimit` limiter
  instance; boss-loot writes use the same limiter type with their own instance
  and budget (POE-317, `newRouterDeps`).

## Gotchas

- `families.go` is generated from
  `desktop/src/lib/mercenaries/__fixtures__/mercenary-stats.json`; do not
  edit it by hand. `families_test.go` re-derives it from the fixture.
- Deploy the server no later than a vocabulary change, for growth and shrink
  alike; otherwise uploads are refused as `rejected_unknown_family`
  ([DEPLOY.md](../../docs/DEPLOY.md)).
- `NewSignature` and `NCC` are ports of the desktop's `icons.rs` and must stay
  numerically identical. The Rust side writes the parity golden in
  `testdata/merc-sig-v2/`; Go only reads it (`parity_golden_test.go`).
- `masked` is position-based: the pixel-centre convention decides which
  positions count, and a mismatched active count makes `NCC` return 0.
- `ParseKey` (removal) does not check the vocabulary; `NewKey` (admission)
  does. Keep that asymmetry so an orphaned family can still be tombstoned.
- `DedupeThreshold` (0.88) is a compile-time copy of the desktop's default
  `icon_match`; the corpus serves it so a client can spot a mismatch.
- A tombstone refuses re-upload of the same art for `RetiredMatchWindow`
  (30 days), then expires.
- Uploads are capped at `MaxSamplesPerKey` (3) live samples per key; near
  duplicates from shifted rects are kept by design.

## See also

- [Deployment](../../docs/DEPLOY.md) — vocabulary deploy order and the POE-215
  registration reset runbook.
- [Mercenaries lifecycle](../../docs/MERCENARIES-LIFECYCLE.md)
