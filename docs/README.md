# ProfitOfExile Documentation

This is the documentation entry point. Documents are classified so historical plans and proposed designs are not mistaken for current behavior.

## Start here

- [Project README](../README.md) — product overview, stack, and development commands.
- [Development setup](DEV-SETUP.md) — current fresh-machine procedure: WSL prerequisites and the shared infra stack, the legacy `profitofexile.localhost` host naming, the Windows toolchain, `desktop/` sync, the three build-time variables a dev build needs to behave like a release, and running the desktop app under `npx tauri dev`.
- [Product vision](product-vision.md) — historical strategy-simulation domain and future scope, plus the owner's dated lab farming requirements (§ 11); not current architecture.
- [Trade and Market Data Lifecycles](TRADE-LIFECYCLE.md) — current workflows plus clearly labeled reliability targets for collection, native trade, contributions, optional server trading, pairing, and Mercure; includes current POE-297 restriction/backoff and empty-result behavior.
- [Overlay Guide](OVERLAY-GUIDE.md) — maintained Windows/Tauri overlay mechanics and regression guards.
- [Temple Lifecycle](TEMPLE-LIFECYCLE.md) — normative order of arming, per-press read, OCR and overlay show/hide for the temple module (POE-249, implemented 2026-09-04; one read per key press since 2026-11-13, POE-389); every rule tagged shipped with the commit that shipped it, plus where the POE-257 room valuation, market read and presets live.
- [Boss loot lifecycle](BOSS-LOOT-LIFECYCLE.md) — current native capture, confirmation, runs, statistics and seed import; verified 2026-11-02.
- [Lab font OCR lifecycle](LAB-FONT-OCR-LIFECYCLE.md) — current font and gem readers, craft ledger, including the open gem-read parity question; verified 2026-11-13.
- [Mercenaries lifecycle](MERCENARIES-LIFECYCLE.md) — current Inspect text, per-press capture and triage; verified 2026-11-13 (POE-390).
- [Game facts](GAME-FACTS.md) — current, dated reference of Path of Exile facts the code treats as invariants: one golden door per lab run, temple rooms log nothing, Divine Font wordings and parser anchors, Dedication rules, the 3.30 temple facts (vials and temple-mod items removed, renamed rooms, chest rooms) and the per-tier rarity / pack-size table, exchange sidebar categories, trade complexity, league dates; unvalidated claims kept in their own section.
- [Collector Endpoint Guide](COLLECTOR-ENDPOINTS.md) — current cross-layer recipe for adding a market-data source.
- [Icons](ICONS.md) — current procedure for adding or changing an icon, and why seeding precedes deploy.
- [Game art sourcing](GAME-ART-SOURCING.md) — current procedure for finding and extracting game art (CDN item art, atlas-tree sprites, minimap and quest icons from the game files) for static desktop UI assets, plus the provenance of the shipped sidebar icons.
- [Deployment](DEPLOY.md) — how main reaches production, why the deploy is path-filtered, and what a green pipeline does not tell you, desktop release channels (stable / beta by device role), the public-repo rules for beta testers, and the one-off POE-215 merc registration-reset runbook.
- [Desktop release](DESKTOP-RELEASE.md) — current procedure for a desktop version bump, tag and push, and the Discord announcement's format and dispatch.
- [League Schema Migration Runbook](LEAGUE-SCHEMA-MIGRATION-RUNBOOK.md) — current POE-127 CLI rollover procedure, plus the POE-119 migration gate and rehearsal requiring the matching POE-120/POE-121 application revision.
- [Currency Exchange row invariant](CURRENCY-EXCHANGE-ROW-INVARIANT.md) — current normative spec for what one exchange row's numbers mean: the one scale every figure counts, the one price basis they are quoted at, and the single labeled deviation from it.
- [Architecture decisions](adr/) — accepted and superseded architecture decisions.

## Proposed specifications

Tracker task and epic descriptions are canonical for active specifications. They
are not mirrored into this repository. Two proposed, unimplemented
specifications currently describe planned behavior:

- `POE-118` — Mercure lifecycle reliability and event coordination.
- `POE-88` — LabCompass fidelity restoration and overlay SSOT.

`POE-117` is delivered: league ownership and admission are recorded in
[ADR-009](adr/009-league-scoped-repository-convention.md), market-data retention in
[ADR-034](adr/034-market-data-is-retained-for-21-days.md), and
rollover in [ADR-011](adr/011-wipe-the-outgoing-league-at-rollover-preserve-it-as-a-dump.md).
`POE-118` depends on that delivered league boundary and on `POE-88`.

## Accepted architecture decisions

- [ADR-001: Go module path](adr/001-go-module-path-short-local-identifier.md)
- [ADR-003: Direct pgx, no ORM](adr/003-no-orm-direct-pgx-queries.md)
- [ADR-004: Database migration strategy](adr/004-database-migration-strategy-auto-migrate-on-start-with-golang-migrate.md)
- [ADR-005: Gem snapshot row model](adr/005-gem-snapshots-unified-row-model.md)
- [ADR-006: Database-backed gem colors](adr/006-gem-colors-database-backed-upsert-lookup-table-with-in-memory-resolver.md)
- [ADR-007: Unified analysis pipeline](adr/007-v3-hybrid-analysis-unified-pipeline-with-trade-enriched-features.md)
- [ADR-008: Current Go package architecture](adr/008-current-go-package-architecture.md)
- [ADR-009: League-scoped repository convention](adr/009-league-scoped-repository-convention.md)
- [ADR-010: Archived league history is retained indefinitely](adr/010-archived-league-history-is-retained-indefinitely.md) — retention superseded by ADR-034
- [ADR-011: Wipe the outgoing league at rollover; preserve it as a dump](adr/011-wipe-the-outgoing-league-at-rollover-preserve-it-as-a-dump.md)
- [ADR-012: Icons are pre-seeded from an allowed IP and content-addressed](adr/012-icons-are-pre-seeded-from-an-allowed-ip-and-cached-by-content-address.md)
- [ADR-013: UI picks persist in a schema-less prefs map](adr/013-ui-picks-persist-in-a-schema-less-prefs-map.md)
- [ADR-014: Desktop features are modules with a work toggle and a view page](adr/014-desktop-features-are-modules-with-a-work-toggle-and-a-view-page.md)
- [ADR-015: Exchange quality gates live client-side; the server serves everything sane](adr/015-exchange-quality-gates-live-client-side-the-server-serves-everything-sane.md)
- [ADR-016: Expected ROI is a cross-hour simulation; displayed prices stay single-hour](adr/016-expected-roi-is-a-cross-hour-simulation-displayed-prices-stay-single-hour.md)
- [ADR-017: No default engine floor may hide a live market](adr/017-no-default-engine-floor-may-hide-a-live-market.md)
- [ADR-018: Flags mark; they never order](adr/018-flags-mark-they-never-order.md)
- [ADR-019: Nothing a module draws may cover what that module reads](adr/019-nothing-a-module-draws-may-cover-what-that-module-reads.md)
- [ADR-020: One shared screen scale; a module corroborates or withholds](adr/020-one-shared-screen-scale-a-module-corroborates-or-withholds.md)
- [ADR-021: A module draws one window on the game's monitor, and widgets inside it](adr/021-a-module-draws-one-window-on-the-game-monitor-and-widgets-inside-it.md) — Proposed
- [ADR-022: Room values are chaos-denominated and market-fed; presets are Default and Custom](adr/022-room-values-are-chaos-denominated-and-market-fed-presets-are-default-and-custom.md) — includes fallback architect tie ordering and the final-incursion R4 gate.
- [ADR-023: A window excluded from the grab may cover what its module reads](adr/023-a-window-excluded-from-the-grab-may-cover-what-its-module-reads.md) — amends ADR-019
- [ADR-024: Module OCR positions are placed from the screen slice, not located](adr/024-module-ocr-positions-are-placed-from-the-screen-slice-not-located.md) — Accepted; read its dated amendments for delivered placement and fallback behavior.
- [ADR-025: A capture reads once, re-reads only the unknown, then stops; only a manual scan moves its geometry](adr/025-a-capture-reads-once-re-reads-only-the-unknown-then-stops-only-a-manual-scan-moves-its-geometry.md) — Accepted; Temple shipped; Merc geometry `c5e71acc`, read budget `2f53ee61` (resolvable local history).
- [ADR-026: Price tiering is one leaf package; callers own eligibility and cutoff](adr/026-price-tiering-is-one-leaf-package-callers-own-eligibility-and-cutoff.md)
- [ADR-027: Trade is the primary gem price; poe.ninja is the fallback](adr/027-trade-is-the-primary-gem-price-poe-ninja-is-the-fallback.md)
- [ADR-028: Boss loot capture and ownership](adr/028-boss-loot-capture-and-ownership.md)
- [ADR-029: Overlay widget action boundary](adr/029-overlay-widget-action-boundary.md)
- [ADR-030: Paginated lists page, sort and filter in the backend](adr/030-paginated-lists-page-sort-and-filter-in-the-backend.md)
- [ADR-031: Proxy: one setting for every transport, and it fails closed](adr/031-proxy-one-setting-every-transport-fails-closed.md)
- [ADR-032: One price engine: a key per market, a pure resolver, and a book](adr/032-one-price-engine-key-per-market-resolver-and-book.md) — Accepted; amended 2026-11-25 (POE-403, provisional): evidence gate for tiers, TOP and Font EV; resolver/book consumer switch still in POE-310.
- [ADR-033: One versioned privacy notice gates every server request](adr/033-one-versioned-privacy-notice-gates-every-server-request.md)
- [ADR-034: Market data is retained for 21 days](adr/034-market-data-is-retained-for-21-days.md) — supersedes the retention parts of ADR-010 and ADR-011
- [ADR-035: A read-key press sweeps only after every banked probe missed, once per screen setup](adr/035-a-read-key-press-sweeps-only-after-every-banked-probe-missed-once-per-screen-setup.md) — amends ADR-025 temple clause 4
- [ADR-036: Manual OCR regions replace placement while Manual is on](adr/036-manual-ocr-regions-replace-placement-while-manual-is-on.md) — Accepted; POE-411 Manual-only geometry exception, including the Font-save amendment.

Superseded:

- [ADR-002: Hexagonal/CQRS vertical-slice proposal](adr/002-internal-architecture-hexagonal-cqrs-vertical-slice.md) — superseded by ADR-008 after implementation evolved into flat feature packages.

ADRs record decisions at a point in time. If implementation later supersedes a decision, add a new ADR and update the earlier status rather than silently rewriting history.

Each ADR keeps its existing `uid` frontmatter and carries a `## Enforcement`
section in the body with `Tier:`, `Scope:` and `Summary:` fields. The delivery
auditor reads those body fields: `required` marks a system contract; `suggested`
is advisory; `informational` records superseded or deprecated decisions. Scope
names the governed surfaces, and Summary states the decision with its accepted
amendments. Status and dated amendments still determine which clauses apply; a
tier does not promote a proposal or restore a superseded clause.

## Current guides and narratives

- [Boss loot lifecycle](BOSS-LOOT-LIFECYCLE.md) — capture, confirmation, Results/Runs/Settings, server API and import.
- [Lab font OCR lifecycle](LAB-FONT-OCR-LIFECYCLE.md) — font and gem readers, round ledger lifecycle.
- [Mercenaries lifecycle](MERCENARIES-LIFECYCLE.md) — Inspect arming, capture and triage.
- [Device data retention](DATA-RETENTION.md) — current device data retention purge job.
- [Trade and Market Data Lifecycles](TRADE-LIFECYCLE.md) — mixed current/target guide with per-section labels; server gate hardening verified 2026-10-23 (POE-297).
- [Overlay Guide](OVERLAY-GUIDE.md) — current click-through, positioning, lifecycle distinctions, and Windows regression guards.
- [Collector Endpoint Guide](COLLECTOR-ENDPOINTS.md) — current endpoint extension procedure, verified against the fragments implementation.
- [Icons](ICONS.md) — current icon maps, cache-seeding order, and the puller/repopulate steps.
- [Game art sourcing](GAME-ART-SOURCING.md) — current sources and extraction recipes for static UI art, including the minimap Id→sprite-cell mapping.
- [Deployment](DEPLOY.md) — current deploy workflow, filter derivation, manual-dispatch cases, and the accepted verification gap.
- [Desktop release](DESKTOP-RELEASE.md) — current release steps and Discord announcement rules; verified 2026-11-28.
- [Development setup](DEV-SETUP.md) — current WSL + Windows dev-machine procedure and the daily edit/sync/run loop.
- [Analysis Cache Guide](ANALYSIS-CACHE.md) — current `lab.Cache` topology, tick chain, tenancy and concurrency contract, cold start, the sparkline series cache, and the shared signal-history seed and cold-read retention window.
- [Game facts](GAME-FACTS.md) — current game-side invariants with dates and sources, separate from codebase facts.
- [Patch-notes impact pass](PATCH-NOTES-IMPACT.md) — current procedure for turning a league's patch notes into an impact report and a tracker epic with one task per change; verified 2026-11-12.
- [Currency Exchange row invariant](CURRENCY-EXCHANGE-ROW-INVARIANT.md) — current normative spec for the exchange row: the invariant equations, the rendering rules, the re-affirmed exemptions, and the closure-test enforcement tiers.
- [Server trade gate hardening review — 2026-10-23](history/2026-10-23-trade-gate-hardening.md) — POE-297 timeout mechanisms, dedup event review catch, regression locations and pending runtime gates.
- [Temple advisor feedback investigation — 2026-10-23](history/2026-10-23-temple-advisor-feedback.md) — seven reported choices, bounded fixes, verification limits and an unimplemented R4 policy proposal.
- [Historical overlay debugging notes](history/overlay-debugging-notes.md) — preserved runtime discoveries and obsolete implementation generations; not a current recipe.

## Go package READMEs

Current; each README states its own "Last verified" date (POE-545).

- [internal/bossloot](../internal/bossloot/README.md) — versioned, device-owned boss loot run storage, history and drop statistics behind /api/boss-loot.
- [internal/coalesce](../internal/coalesce/README.md) — shared coalesced-rerun loop for feature recomputes.
- [internal/collector](../internal/collector/README.md) — poe.ninja fetch, snapshot storage and Mercure notify loop run by cmd/collector.
- [internal/db](../internal/db/README.md) — pgx pool sizing and embedded golang-migrate migrations.
- [internal/device](../internal/device/README.md) — desktop device registry, roles and role-derived update channel and feature visibility.
- [internal/exchange](../internal/exchange/README.md) — Currency Exchange feed ingest, plays engine and ranking, paged plays, item asset and the app-wide divine rate.
- [internal/gemrule](../internal/gemrule/README.md) — the Heist-only gem rule shared by collector, lab and backtest queries, in Go and SQL form.
- [internal/harvest](../internal/harvest/README.md) — Harvest Flipping read model: embedded family data, prices from exchange rows, and tiers per horizon.
- [internal/icons](../internal/icons/README.md) — embedded icon URL maps and the persistent on-disk cache behind /api/icon/{type}/{name} and the /api/gem-icon alias.
- [internal/lab](../internal/lab/README.md) — gem-farming analyses (transfigure, Font, Dedication, double-corruption, V2 signals), the in-memory analysis cache, and the lab layout, lab-run and Font-session repositories.
- [internal/league](../internal/league/README.md) — league scope, advisory-lock process fences and rollover prepare/activate/wipe.
- [internal/mercenary](../internal/mercenary/README.md) — shared merc support-icon template pool: signature format, accept rules and tombstones.
- [internal/mercure](../internal/mercure/README.md) — the one Mercure JWT signer, the hub publisher and the shared topic constants.
- [internal/price](../internal/price/README.md) — price engine leaves: market keys and resolver, book and revisit scheduler, evidence grade, gem colours, tier algorithm.
- [internal/ratelimit](../internal/ratelimit/README.md) — in-memory per-device token bucket for merc and boss-loot writes.
- [internal/retention](../internal/retention/README.md) — daily two-year device-data anonymisation and device purge.
- [internal/server](../internal/server/README.md) — chi router, HTTP handlers, middleware (access log, device identity) and the server's Mercure SSE subscriber with its league guard.
- [internal/temple](../internal/temple/README.md) — temple market read model: room sale deltas over the floor and unique prices from the seven item feeds.
- [internal/trade](../internal/trade/README.md) — server GGG trade gate, upstream rate limiter, league-bound lookup cache and `trade_lookups` store.
- [internal/useragent](../internal/useragent/README.md) — the server's GGG User-Agent and build-revision resolver.

## Dated research

- [PoE Trade API Research — 2026-03-16](RESEARCH-poe-trade-api.md) — historical research notes. Verify unstable API/policy facts against current official documentation before implementation.
- [Gem Market Findings — March 2026](research/market-findings-2026-03.md) — preserved seven-day research observations without a reproducible query artifact; rerun before using as current truth.

## Proposed specifications

- [Merc overlay: in-place marks and a beside panel](superpowers/specs/2026-09-07-merc-overlay-in-place-design.md) — proposed/unimplemented (POE-274); the target form of the merc verdict overlay, its automatic fallback to the shipped strip, and the design sources beside it.

## Historical architecture, designs, and plans

These are retained as implementation history. They may contain obsolete paths, APIs, topology, or incomplete work and must not override current code, accepted ADRs, or active proposed specifications.

- [Architecture rewrite baseline — 2026-03-12](history/architecture-rewrite-2026-03-12.md)
- [Frontend design](FRONTEND-DESIGN.md)
- [Session tracker design](superpowers/specs/2026-03-16-session-tracker-design.md)
- [Trade API integration design](superpowers/specs/2026-03-16-trade-api-integration-design.md)
- [Desktop screen-reader proof of concept](superpowers/specs/2026-03-27-desktop-screen-reader-poc-design.md)
- [Desktop app-shell design](superpowers/specs/2026-03-28-desktop-app-shell-design.md)

## Third-party documentation

Do not vendor copies of third-party documentation into this repository. Verbatim HTML snapshots of the official Path of Exile developer documentation were removed on 2026-07-22: they carried no provenance metadata, redistributed copyrighted content from a public repository, and went stale. Read upstream documentation at its source and record the distilled, dated findings in a research document such as [the PoE trade API research](RESEARCH-poe-trade-api.md).

## Documentation maintenance rules

Every new architecture/design document should state:

- Status: current, accepted, proposed/unimplemented, historical, superseded, or dated research.
- Last verified date where factual behavior is described.
- What the document is canonical for.
- Which document supersedes it, when applicable.

Write runbook shell commands so they paste as-is: give each operator-supplied
value a named variable set on its own line (`PREVIOUS_VERSION=...`, then
`VERSION="$PREVIOUS_VERSION"` in the command), never an angle-bracket token
such as `<version>`, which the shell reads as a redirection.

Documentation changes should run a relative-link check in CI. Public documentation must not contain credentials, real private endpoints, production identifiers, pairing capabilities, device fingerprints, or backup locations.
