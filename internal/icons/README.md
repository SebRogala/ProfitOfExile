# internal/icons — persistent game icon cache and HTTP routes

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Serves Path of Exile item artwork to the web and desktop clients through a persistent on-disk cache.
Name→URL maps are embedded from `urls/*.json` (one file per category: `gems`, `items`, `temple`). On a cache miss the image is fetched once from the mapped URL and written to disk; later requests, also after a restart, are served from disk.
It holds only URLs. The image bytes are never committed, and the cache directory is git-ignored.
It is not the source of static UI art bundled with the desktop app (see `docs/GAME-ART-SOURCING.md`).
Before September 2026 this code lived in `internal/gemicon` (renamed in `dc831b25`); that package no longer exists.

## Published surface

- `NewSets` builds one `Cache` per embedded category under one cache root. `Sets.Add` registers a caller-owned map. Both are used by `internal/server` (`BuildIconSets` in `icon_sets.go`), which adds the `currency-exchange` set from `exchange.IconURLs()`.
- `Sets.Handler` serves `GET /api/icon/{type}/{name}`; `Sets.AliasHandler` serves the compatibility route `GET /api/gem-icon/{name}` for installed desktop builds. Both are registered in `internal/server/server.go`.
- `NewWithMap` / `Cache.Handler` build and serve a single map. No package outside this one calls them directly today.

## Owner decisions

- ADR-012 (`docs/adr/012-icons-are-pre-seeded-from-an-allowed-ip-and-cached-by-content-address.md`): maps are `//go:embed`-compiled, so adding an icon needs a redeploy; production cannot fetch from poewiki, so its cache volume must be pre-seeded; the cache file is addressed by the source URL.
- POE-135: one map file per category in `urls/`. `urlMapFiles` discovers the files, so a new category is one new JSON file. The file basename is the public `{type}`, so renaming a file breaks the API.
- POE-136: cache filename is `safeFileName(name)-shortHash(url).png`, so a corrected URL is a new file and a new fetch.
- POE-177: `NewWithMap` makes the cache map-agnostic so currency exchange icons reuse it.
- POE-221: one cache root (`ICON_CACHE_DIR`) with one sub-directory per set.
- POE-366: the nine removed Vials were dropped from `temple.json`; `scripts/generate-temple-icons.py` generates that map.
- The alias index covers only the embedded categories. Caller-owned sets such as `currency-exchange` are typed-only and must never be served by the alias (`Sets.Add` comment, `docs/ICONS.md`).

## Gotchas

- Each map needs its own cache directory. Two maps in one directory can serve one set's artwork under the other's name (`NewWithMap` comment).
- A 404 carries `Cache-Control: no-store` on purpose (`notFoundCacheControl`). Without it clients cached the 404 and kept showing the "?" fallback after the icon was added.
- A failed upstream fetch returns 502, writes nothing and is logged with the source URL. In production an unseeded name fails this way on every request until the volume is seeded.
- A malformed category disables only itself. `NewSets` returns a usable partial `Sets` together with a non-nil error; callers must not treat the error as fatal.
- A name found in two category files is dropped from the alias index (`mergeCategoryMaps`) but stays on its typed route.
- `shortHash` and the `-` separator in `filePath` are mirrored in `scripts/download-gem-icons.py`; `TestShortHash_pinnedVector` and the script's `_self_check` pin the same vector. Change both together.
- The ETag memo is safe only because the embedded map cannot change while the process runs (`etagOf`).
- `icons_test.go` pins the entry count of each category map; adding or removing an icon updates that test.
- Use GET, not HEAD, to check a route: only GET is registered (`docs/ICONS.md`, Verification).

## See also

- [Icons](../../docs/ICONS.md) — routes, cache layout, adding an icon, production seeding.
- [ADR-012](../../docs/adr/012-icons-are-pre-seeded-from-an-allowed-ip-and-cached-by-content-address.md)
- [Game art sourcing](../../docs/GAME-ART-SOURCING.md)
