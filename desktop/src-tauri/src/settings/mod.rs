//! Persistent settings — saved to JSON in the Tauri app data directory.
//!
//! Loaded on startup, saved on every change. Settings that aren't in the file
//! use defaults (forward-compatible with new fields).

pub(crate) mod commands;

use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use tauri::Manager;

const SETTINGS_FILENAME: &str = "settings.json";

/// The trade staleness selections, owned by `AppState.trade_settings`.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct TradeSettings {
    /// Yellow indicator threshold for trade data age (seconds).
    pub trade_stale_warn_secs: u32,
    /// Red indicator threshold for trade data age (seconds).
    pub trade_stale_critical_secs: u32,
    /// Auto-refresh trade data after this many seconds.
    pub trade_auto_refresh_secs: u32,
    /// Whether auto-trade is enabled (fetch trade data automatically on compare).
    pub auto_trade_enabled: bool,
}

impl Default for TradeSettings {
    fn default() -> Self {
        Self {
            trade_stale_warn_secs: DEFAULT_TRADE_STALE_WARN_SECS,
            trade_stale_critical_secs: DEFAULT_TRADE_STALE_CRITICAL_SECS,
            trade_auto_refresh_secs: DEFAULT_TRADE_AUTO_REFRESH_SECS,
            auto_trade_enabled: false,
        }
    }
}

/// The compass and shrine-warning selections, owned by
/// `AppState.compass_settings`.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct CompassSettings {
    pub compass_mode: String,
    pub compass_strategy: String,
    pub compass_difficulty: String,
    pub shrine_warn_enabled: bool,
    pub shrine_warn_size: String,
    pub shrine_warn_corner: String,
    pub shrine_warn_on_take: String,
}

impl Default for CompassSettings {
    fn default() -> Self {
        Self {
            compass_mode: String::from("minimap"),
            compass_strategy: String::from("darkshrines-on-route"),
            compass_difficulty: String::from("Uber"),
            shrine_warn_enabled: true,
            shrine_warn_size: String::from("medium"),
            shrine_warn_corner: String::from("bottom-right"),
            shrine_warn_on_take: String::from("green"),
        }
    }
}

/// The lab page's persisted selections, owned by `AppState.lab_settings`.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct LabSettings {
    /// Lab mode: "Normal" (default) or "Dedication".
    /// Controls OCR vocabulary, font session metadata, and comparator behaviour.
    /// The selection is persisted; a manual override lasts until Plaza.
    pub lab_mode: String,
    /// Session queue auto-clear timer in minutes (default: 2).
    pub autoclear_minutes: u32,
    /// Dedication rankings pool selector: "skill" (default) or "transfigured".
    pub dedication_pool: String,
    /// Dedication corrupted variant selector: "21/23" (default) or "21/20".
    /// Each variant is its own market, so it selects the EV table, the rankings
    /// and the comparator the Dedication views read, together.
    pub dedication_variant: String,
    /// Normal-mode market selector: "20/20" (default), "20/0", "1/20" or "1/0".
    /// The Normal counterpart of `dedication_variant`, and read for the same
    /// reason: it is the market OCR'd gems are priced against, on this window
    /// and on any paired web view.
    pub normal_variant: String,
    /// Show low-confidence gems in rankings. Absent from the file → `false`
    /// (this field-level default); fresh install or reset → `true`
    /// (`LabSettings::default`).
    #[serde(default)]
    pub show_low_confidence: bool,
    #[serde(default)]
    pub show_all_lens_feeders: bool,
}

impl Default for LabSettings {
    fn default() -> Self {
        Self {
            lab_mode: "Normal".to_string(),
            autoclear_minutes: 2,
            dedication_pool: "skill".to_string(),
            dedication_variant: "21/23".to_string(),
            normal_variant: "20/20".to_string(),
            // Default ON — see the note in the web BestPlays component: at
            // 20-level variants a thin market is normal, so hiding flagged gems
            // by default reproduces the POE-131 ranking gap.
            show_low_confidence: true,
            show_all_lens_feeders: false,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(default)]
pub struct Settings {
    pub boss_loot: crate::loot_capture::LootSettings,
    pub read_hotkey: Salvaged<crate::read_hotkey::ReadHotkeySettings>,
    pub exchange_read: Salvaged<crate::exchange_read::ExchangeReadSettings>,
    pub overlay_dismiss: Salvaged<crate::overlay_dismiss::DismissSettings>,
    /// None means the legacy numberFormat preference has not migrated yet.
    pub number_format: Option<crate::loot_capture::NumberFormat>,
    pub client_txt_path: String,
    pub server_url: String,
    pub window: Option<WindowSettings>,
    pub sidebar_open: bool,
    pub comparator_overlay: Option<OverlaySettings>,
    pub compass_overlay: Option<OverlaySettings>,
    pub pathstrip_overlay: Option<OverlaySettings>,
    pub timer_overlay: Option<OverlaySettings>,
    /// The merc verdict overlay's geometry (POE-199). Placed by the user in
    /// Settings → Overlay Positions; the `mercenary` MODULE flag, not
    /// `enabled`, decides whether the window exists.
    pub mercenary_overlay: Option<OverlaySettings>,
    /// Master toggle for all lab overlays (compass + pathstrip + timer).
    pub lab_overlays_enabled: bool,
    /// The trade staleness selections, flattened so the file keeps their flat
    /// keys at this position — see `TradeSettings`.
    #[serde(flatten)]
    pub trade: TradeSettings,
    /// The compass selections, flattened like `trade` — see `CompassSettings`.
    #[serde(flatten)]
    pub compass: CompassSettings,
    /// Timer overlay background opacity (0.0–1.0, default 0.75).
    pub timer_bg_opacity: Option<f32>,
    /// Timer overlay text stroke/outline enabled (default true).
    pub timer_text_stroke: Option<bool>,
    /// The lab selections, flattened so the file keeps their flat keys at this
    /// position — see `LabSettings`.
    #[serde(flatten)]
    pub lab: LabSettings,
    /// Schema-less UI view preferences (sort mode, colour filter, row limit…).
    /// The frontend owns the keys and values; Rust stores and persists the map
    /// blindly. Add a typed field here only when Rust itself reads the value.
    #[serde(default)]
    pub ui_prefs: std::collections::HashMap<String, String>,
    /// Per-module enabled flags — a DELTA, not the full registry map. Only
    /// entries that differ from the module's `default_enabled` are written
    /// (plus keys this build does not recognise, kept verbatim), so a later
    /// version that flips a default still reaches users who never chose.
    /// See src/modules.rs. Container-level `#[serde(default)]` covers the
    /// absent-field case; `modules_or_default` covers a present-but-wrong one.
    #[serde(default, deserialize_with = "modules_or_default")]
    pub modules: std::collections::HashMap<String, bool>,
    /// The four tunable fields of the temple strategy profile. Absent means the
    /// Locus/Doryani Rush's own values — see `TempleProfileSettings::default`.
    ///
    /// **camelCase inside**, unlike the rest of this file. Both temple structs
    /// are the webview's wire types first (they are command arguments and slice
    /// fields), and one struct with two serialisations plus a DTO to convert
    /// between them is a worse trade than a documented deviation in one block
    /// of the file. See `TempleConfig`'s own note.
    #[serde(default)]
    pub temple_profile: crate::temple::slice::TempleProfileSettings,
    /// The two temple config flags: the Atlas passive and the scarab.
    /// camelCase inside — see `temple_profile`.
    #[serde(default)]
    pub temple_config: crate::temple::strategy::TempleConfig,
    /// Which room valuation is in force — `"default"` or `"custom"`
    /// (POE-257). Absent means Default.
    ///
    /// Container-level `#[serde(default)]` covers the absent-field case;
    /// `Salvaged` covers a present-but-wrong one, for the reason
    /// `modules_or_default` exists — and remembers that it did, so
    /// `apply_to_state` can say so out loud.
    #[serde(default)]
    pub temple_preset: Salvaged<crate::temple::preset::Preset>,
    /// The Custom valuation's rates and per-room chaos overrides. camelCase
    /// inside — see `temple_profile`.
    ///
    /// A SEPARATE field from `temple_preset` on purpose: the table has to
    /// survive periods of not being the preset in force, or switching to
    /// Default and back would hand the player an empty table. It is also the
    /// one temple block whose bad entries do NOT reject the whole field —
    /// see `apply_to_state`.
    ///
    /// Container-level `#[serde(default)]` covers the absent-field case;
    /// `Salvaged` covers a present-but-wrong one, for the reason
    /// `modules_or_default` exists — and remembers that it did, so
    /// `apply_to_state` can say so out loud.
    #[serde(default)]
    pub temple_custom: Salvaged<crate::temple::preset::TempleCustomSettings>,
    /// The guides taking NO part in the merc verdict (POE-199).
    ///
    /// A TYPED field rather than a `ui_prefs` entry, and deliberately against
    /// ADR-013's default: two windows read this value, so the map — fetched
    /// once per webview and written back with no notification — could leave
    /// the page and the overlay printing different headlines for one
    /// mercenary. Rust owns it and `ssot::compose_snapshot` echoes it.
    ///
    /// `None` means NEVER WRITTEN, which is what the one-time migration from
    /// the old `mercSourcesOff` preference keys on — see
    /// `mercenary::sources::migrate_sources_off`. It is not the same as
    /// `Some(vec![])`, which means the user chose "every guide on".
    #[serde(default)]
    pub merc_sources_off: Option<Vec<String>>,
    /// Whether the captured mercenary is auto-searched on the trade site
    /// (POE-202).
    ///
    /// TYPED for the same reason as `merc_sources_off`: the page and the
    /// verdict overlay both render off the merc slice, and the Rust capture
    /// loop is the thing that has to READ this to decide whether to spend a
    /// search — a `ui_prefs` entry lives in the webview and the loop cannot see
    /// it. Default ON (`mercenary::DEFAULT_TRADE_AUTO`).
    #[serde(default = "default_merc_trade_auto")]
    pub merc_trade_auto: bool,
    /// The lowest support tier the captured search accepts, 1..=3 (POE-202).
    /// Typed for the same reason as `merc_trade_auto`. CLAMPED on load, not
    /// refused and not reset: a hand-edited 0 means "as loose as it goes" and
    /// becomes 1, a 9 means "exactly as read" and becomes 3, which is what the
    /// query builder would do with either anyway. Reported, because the file
    /// and the running value now disagree.
    #[serde(default = "default_merc_tier_floor")]
    pub merc_tier_floor: u8,
    /// The screen and game-UI scale the merc module last MEASURED on the frame
    /// (POE-214 D2), remembered across restarts. `None` on a fresh install and
    /// until the first recruit window is fitted.
    ///
    /// Written by whichever module measured the screen — the merc gold frame,
    /// or a temple Entrance-plate anchor since POE-234 WI-2, which also retired
    /// the `temple_calibration` field this used to sit beside. It is the ONE
    /// remembered geometry now: nothing re-verifies it at load, so a value
    /// carried over from another monitor stays readable until some module
    /// captures this one; see `apply_to_state`.
    #[serde(default)]
    pub screen_scale: Option<ScreenScaleSetting>,
    /// Where the user put each overlay WIDGET (POE-225), keyed
    /// `"<module>.<widget>"` — `"temple.door"`, and `"temple.board"` on any
    /// machine that arranged the widgets before POE-244 retired that one.
    ///
    /// A map rather than a field per widget because the widgets are declared in
    /// the frontend registry (`src/lib/overlay/widgets/widget-registry.ts`) and
    /// a module adding one must not need a Rust field, a getter, a setter and a
    /// line in [`persist_overlay_settings`] before it can be placed. A key this
    /// build no longer declares is carried through untouched rather than
    /// pruned: an id is dropped only when its module is removed, and silently
    /// deleting placements on a downgrade is worse than keeping a few dead
    /// rows.
    ///
    /// That rule is also the whole migration for a RETIRED widget, and
    /// `temple.board` is the first (POE-244). Its row keeps loading, keeps
    /// being written back, and is never read: the frontend host looks
    /// placements up BY SPEC and Settings lists only what the registry
    /// declares, so an id nothing declares reaches no surface. Inert, not
    /// removed — and a downgrade to a build that still draws the lattice finds
    /// the user's placement where they left it.
    ///
    /// `BTreeMap`, so the file is written in a stable order and a diff of
    /// settings.json is readable.
    ///
    /// UNLIKE [`OverlaySettings`] this is owned by an `AppState` mutex
    /// (`AppState.widgets`) and therefore travels through [`from_state`] like
    /// any other owned field — it must NOT be added to
    /// [`persist_overlay_settings`], which would carry the file's stale copy
    /// back over what the owner just wrote.
    #[serde(default)]
    pub widgets: std::collections::BTreeMap<String, WidgetGeometry>,
    /// The OCR regions mode and Manual set (POE-411, ADR-036). Absent → Auto.
    #[serde(default)]
    pub ocr_regions: crate::ssot::OcrRegionsSetting,
    /// Start WebView2 with `--disable-gpu`, so every window renders on the CPU.
    /// Observed 2026-11-08: while a Discord stream is watched and PoE has
    /// focus, GPU-rendered Chromium surfaces stall for seconds; this flag
    /// cleared it. Read once by [`webview_gpu_disabled_in`] before any webview
    /// exists, so a change applies on the next launch. No `AppState` mutex owns
    /// it: [`persist_overlay_settings`] carries it across saves.
    pub webview_gpu_disabled: bool,
    /// Proxy for every outbound request (POE-360): `http://`, `https://` or
    /// `socks5://`, no credentials; empty = none. Validated by
    /// `http::ProxyUrl::parse` on write and read once by [`proxy_config_at`] at
    /// startup, so a change applies on the next launch. File-owned like
    /// `webview_gpu_disabled`: [`persist_overlay_settings`] carries it.
    pub proxy_url: String,
    /// Whether the trade client (pathofexile.com) uses `proxy_url` too
    /// (POE-360); default on. Read once by [`proxy_config_at`] at startup;
    /// file-owned like `proxy_url`.
    #[serde(default = "default_proxy_trade")]
    pub proxy_trade: bool,
    /// The Data & Privacy notice revision the user accepted (POE-395,
    /// ADR-033); `None` = never accepted. Written by `privacy::accept_at`,
    /// read once at startup by [`privacy_accepted_revision_at`]; file-owned:
    /// [`persist_overlay_settings`] carries it.
    #[serde(default)]
    pub privacy_accepted_revision: Option<u32>,
}

fn default_proxy_trade() -> bool {
    true
}

/// One overlay widget's placement inside its module's fullscreen window
/// (POE-225).
///
/// PHYSICAL pixels, window-relative. The module's window IS one monitor and
/// every capture is that same monitor — the GAME's, on both sides, since
/// POE-237 — so window-relative physical px are also capture px, which is the
/// unit a game-anchored widget would have to be placed in anyway; user-placed
/// and game-anchored widgets therefore share one unit with no conversion
/// between them. Shipped defaults are CSS px
/// in the frontend registry and are converted once, by `physicalGeometry`, the
/// same way `MERC_OVERLAY_DEFAULTS` is.
///
/// `width`/`height` rather than `w`/`h` to match [`OverlaySettings`], which is
/// the other rectangle in this file.
///
/// `visible` is the user's Show checkbox, not a runtime state: a widget hidden
/// here is not rendered at all, and one that has never been configured has no
/// entry and renders at its shipped default.
///
/// `host_width`/`host_height` are the HOST WINDOW this rectangle was placed
/// against, in the same physical pixels (POE-239). They exist because the
/// rectangle alone does not say what it meant: a widget saved near the
/// bottom-right of a 3840x2160 monitor is a pinned-to-the-edge widget on a
/// 1920x1080 one, and the load-time clamp — the only thing that stopped it
/// rendering off-screen — throws the intent away permanently the next time the
/// user presses Save. With the host size stored, the frontend's `rebase()`
/// scales the rectangle back into proportion first and the clamp goes back to
/// being the last-resort safety it was meant to be.
///
/// `0` means UNKNOWN, which every row written before this field existed is:
/// `#[serde(default)]` fills it in, and `rebase` leaves an unknown-host row
/// exactly as it found it, so those rows behave as they always did.
///
/// snake_case on the wire, like the rest of this file. The webview mirror in
/// `overlay/widgets/widget-geometry.ts` spells them the same way; the other
/// four field names happen to be identical in both conventions, which is why
/// there is no `rename_all` here to copy.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct WidgetGeometry {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
    pub visible: bool,
    #[serde(default)]
    pub host_width: u32,
    #[serde(default)]
    pub host_height: u32,
}

/// One entry of [`widgets_for_module`], in the shape the webview reads.
///
/// A struct rather than a `(String, WidgetGeometry)` tuple: serde renders a
/// tuple as a two-element ARRAY, so the TypeScript side would be indexing
/// `entry[0]` / `entry[1]` and a field added later would silently shift.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct WidgetGeometryEntry {
    pub id: String,
    pub geometry: WidgetGeometry,
}

/// Every stored placement belonging to `module`, in key order.
///
/// The `.` is part of the prefix, so a module called `temple` does not collect
/// `temple2.board`. Pure, and separate from the command, so that boundary is
/// testable off a running app.
pub fn widgets_for_module(
    widgets: &std::collections::BTreeMap<String, WidgetGeometry>,
    module: &str,
) -> Vec<WidgetGeometryEntry> {
    let prefix = format!("{module}.");
    widgets
        .iter()
        .filter(|(id, _)| id.starts_with(&prefix))
        .map(|(id, geometry)| WidgetGeometryEntry {
            id: id.clone(),
            geometry: *geometry,
        })
        .collect()
}

/// The persisted form of [`crate::ssot::ScreenSlice`] (POE-214 D2).
///
/// snake_case inside, like the rest of this file and unlike the two temple
/// structs above: nothing sends THIS struct to a webview. A window reads the
/// scale from `ssot.screen`, which is `ScreenSlice`'s own camelCase.
///
/// **No `source` field, deliberately.** Only a frame measurement is ever
/// written here (see [`Self::from_slice`]) and everything read back is
/// `Remembered`, so a stored label could only restate one of those two facts —
/// and a hand-edited one would invite a reader to trust a cue that never
/// measured anything.
#[derive(Debug, Clone, Copy, PartialEq, Serialize)]
pub struct ScreenScaleSetting {
    /// Screen width in physical px, as captured.
    pub width: u32,
    /// Screen height in physical px, as captured.
    pub height: u32,
    /// Game-UI px per reference-fixture px — the unit is documented on
    /// [`crate::ssot::ScreenSlice`], which owns it.
    pub ui_scale: f32,
    /// Unix ms the measurement was taken at, carried through unchanged so an
    /// age survives the restart with the number it belongs to.
    pub measured_at_ms: u64,
    /// WHICH display it was measured on (POE-237) — `crate::capture::Capture`'s
    /// id space, mirrored from [`crate::ssot::ScreenSlice::monitor_id`].
    ///
    /// Persisted because the startup seed is exactly where it is needed: a
    /// player whose two monitors are the same resolution used to load last
    /// session's scale and have nothing able to notice the game had moved, and
    /// the lazy prune (`ssot::drop_if_mismatched`) can only compare what the
    /// file carried. `#[serde(default)]` fills `0` — UNKNOWN — for every file
    /// written before this field existed. Carried, not compared: the display's
    /// identity is `origin` (`ssot::different_display`, ADR-020 2026-09-14).
    #[serde(default)]
    pub monitor_id: u32,
    /// The measured display's top-left in virtual-desktop PHYSICAL px.
    /// `#[serde(default)]` fills `(0, 0)`, which is both the primary monitor
    /// and the unknown value. This is the identity (`ssot::different_display`),
    /// so an unknown origin reads as the primary display.
    #[serde(default)]
    pub origin: (i32, i32),
    /// The capture rectangle in capture-relative physical px. POE-268 stores
    /// the whole captured screen; old files omitted it and deserialize to that
    /// full-capture value, while POE-272 will supply the live client rectangle.
    pub client: [i32; 4],
    /// Capture-relative module origins learned after the screen measurement.
    #[serde(default)]
    pub anchors: Option<crate::ssot::Anchors>,
}

#[derive(Deserialize)]
struct ScreenScaleSettingWire {
    width: u32,
    height: u32,
    ui_scale: f32,
    measured_at_ms: u64,
    #[serde(default)]
    monitor_id: u32,
    #[serde(default)]
    origin: (i32, i32),
    #[serde(default)]
    client: Option<[i32; 4]>,
    #[serde(default)]
    anchors: Option<crate::ssot::Anchors>,
}

impl<'de> Deserialize<'de> for ScreenScaleSetting {
    fn deserialize<D>(deserializer: D) -> Result<Self, D::Error>
    where
        D: serde::Deserializer<'de>,
    {
        let wire = ScreenScaleSettingWire::deserialize(deserializer)?;
        Ok(Self {
            width: wire.width,
            height: wire.height,
            ui_scale: wire.ui_scale,
            measured_at_ms: wire.measured_at_ms,
            monitor_id: wire.monitor_id,
            origin: wire.origin,
            client: wire
                .client
                .unwrap_or([0, 0, wire.width as i32, wire.height as i32]),
            anchors: wire.anchors,
        })
    }
}

impl ScreenScaleSetting {
    /// The persistable form of `slice`, or `None` when it must not be stored.
    ///
    /// This is the normative answer to "what may be remembered", and the
    /// persist TRIGGER ([`crate::ssot::should_remember_screen`]) only decides
    /// when to spend a write.
    ///
    /// `verified_this_session` is DROPPED here — this struct has no such field
    /// (POE-240). Verification is a statement about the run that made it, so
    /// carrying it into the file would let next session's startup seed claim a
    /// screen it has not looked at.
    ///
    /// - `MercFrame` — stored. The gold frame is the cue POE-214 exists to
    ///   measure.
    /// - `TempleAnchor` — stored, for the same reason (POE-234 WI-2): it is a
    ///   full-resolution template match against `anchor::NCC_FLOOR`, not an
    ///   estimate. The `k` it converts through is good to about a per cent, and
    ///   that per cent is the reason `ssot::accepts` will not let it displace a
    ///   standing merc reading — but it is not a reason to forget the ONLY
    ///   measurement a machine whose recruit window never opens will ever have.
    ///   It is read back as `Remembered`, like every other stored value.
    /// - `MercOcr` — refused. It is the line-pitch estimate that sits 6-12 px
    ///   off the frame, and next session would read it back under the same
    ///   `remembered` label a real measurement gets, with no way to tell them
    ///   apart. **Refusing it must not null what is already stored**, and this
    ///   function cannot tell the difference: `persist_settings` rewrites the
    ///   whole file from `from_state`, so on its own a `None` here would erase
    ///   a remembered measurement on the first save after an OCR-only tick —
    ///   for exactly the users whose frame fit never lands. That is what
    ///   [`preserve_screen_scale`] exists to prevent; the two are one rule read
    ///   together.
    /// - `Remembered` — stored unchanged, which is what lets a session that
    ///   loaded a value and never measured write back what it loaded instead of
    ///   nulling it on the first unrelated save.
    /// - `Capture` — stored (POE-278). It is derived rather than measured off
    ///   the art, which is why it verifies nothing and yields to every real cue
    ///   — but "derived" is not "unreliable": the dimensions, display, origin
    ///   and client it carries are read off a real grab, and the scale is
    ///   arithmetic that will reproduce identically on the next grab of the
    ///   same screen. Refusing it would mean a Recalibrate press bought the
    ///   user one session, and a machine running neither module would be back
    ///   to the hard 1080p assumption on every restart — the state POE-278 was
    ///   filed for. It reads back as `Remembered`, like everything else stored.
    pub fn from_slice(slice: &crate::ssot::ScreenSlice) -> Option<Self> {
        match slice.source {
            crate::ssot::ScreenScaleSource::MercOcr => None,
            crate::ssot::ScreenScaleSource::MercFrame
            | crate::ssot::ScreenScaleSource::TempleAnchor
            | crate::ssot::ScreenScaleSource::Remembered
            | crate::ssot::ScreenScaleSource::Capture => Some(Self {
                width: slice.width,
                height: slice.height,
                ui_scale: slice.ui_scale,
                measured_at_ms: slice.measured_at_ms,
                monitor_id: slice.monitor_id,
                origin: slice.origin,
                client: slice.client,
                anchors: slice.anchors,
            }),
        }
    }

    /// The stored numbers as a slice, always labelled `Remembered` — a load is
    /// not a measurement, and the label is the only thing that says so.
    ///
    /// `verified_this_session` is seeded from
    /// [`crate::ssot::verifies_the_screen`], which answers `false` here for the
    /// same reason: nothing this run has looked at the screen (POE-240). The
    /// field is deliberately absent from the STORED struct, so the flag cannot
    /// survive a restart even by accident.
    pub fn to_slice(&self) -> crate::ssot::ScreenSlice {
        let source = crate::ssot::ScreenScaleSource::Remembered;
        crate::ssot::ScreenSlice {
            width: self.width,
            height: self.height,
            ui_scale: self.ui_scale,
            source,
            measured_at_ms: self.measured_at_ms,
            verified_this_session: crate::ssot::verifies_the_screen(source),
            monitor_id: self.monitor_id,
            origin: self.origin,
            client: self.client,
            anchors: self.anchors,
        }
    }

    /// Whether these numbers can describe a screen at all.
    ///
    /// Every consumer of the slice multiplies a rect by `ui_scale`, so a
    /// hand-edited `0` would not degrade an answer, it would erase one, and
    /// nothing downstream re-checks this value: the temple re-verifies the hint
    /// it DERIVES from this against `anchor::NCC_FLOOR` on every board, but a
    /// zero never becomes a hint at all. Refused at load instead; see
    /// `apply_to_state`.
    ///
    /// `> 0.0` already refuses `NaN` (every comparison with it is false), but
    /// NOT an infinity: serde deserialises an `f32` through `f64` and narrows
    /// with a saturating `as` cast, so a literal serde_json accepts as f64 yet
    /// exceeding `f32::MAX` (`1e300`) arrives here as `f32::INFINITY`, which
    /// is `> 0.0`. Only `1e999`-class literals are refused by the parser. Hence
    /// the explicit `is_finite()`; the `f32::INFINITY` row of the refusal
    /// table pins it.
    fn is_sane(&self) -> bool {
        self.width > 0 && self.height > 0 && self.ui_scale.is_finite() && self.ui_scale > 0.0
    }
}

/// The shipped auto-search default — ON, see `mercenary::DEFAULT_TRADE_AUTO`.
fn default_merc_trade_auto() -> bool {
    crate::mercenary::DEFAULT_TRADE_AUTO
}

/// The shipped tier floor — 3, the mercenary exactly as read.
fn default_merc_tier_floor() -> u8 {
    crate::mercenary::DEFAULT_TIER_FLOOR
}

/// Tolerant reader for `Settings.modules`: keeps every key whose value is a
/// real bool and drops the rest, so neither a wrong-shaped map nor one bad
/// entry can take out anything else.
///
/// Without this, one bad `modules` value discards the ENTIRE settings file —
/// `load` falls back to `Settings::default()`, so every unrelated preference
/// (server URL, capture regions, overlay layout) is silently reset. And a
/// whole-map typed deserialize fails as a unit, so a single non-bool entry
/// (a newer build's key, a hand edit) would erase the user's valid choices
/// alongside it. The map is a schema-less key/value area written by two
/// different code paths, which is exactly where a wrong shape can turn up.
fn modules_or_default<'de, D>(
    deserializer: D,
) -> Result<std::collections::HashMap<String, bool>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    // Settings are JSON only, so the value is always representable; taking it
    // as a `Value` first is what makes the salvage possible at all — a failed
    // typed deserialize has already consumed the deserializer.
    let raw = serde_json::Value::deserialize(deserializer)?;
    let Some(entries) = raw.as_object() else {
        return Ok(Default::default());
    };
    Ok(entries
        .iter()
        .filter_map(|(k, v)| v.as_bool().map(|b| (k.clone(), b)))
        .collect())
}

/// A settings block that may have been SALVAGED: the file held a value this
/// build cannot read, so the default stands in and the fact is remembered.
///
/// # Why the salvage exists at all
///
/// `Settings` deserialises as a unit, so one wrong-typed entry inside a block
/// — `"rooms": {"gem": "a lot"}` in a hand-edited file, a shape a later build
/// writes — fails the WHOLE file, `load` falls back to `Settings::default()`,
/// and every unrelated preference the user ever set (server URL, capture
/// regions, overlay layout) is silently reset. `modules_or_default` was
/// written for exactly that, and the two temple blocks are the other
/// schema-shaped areas a hand edit can reach.
///
/// # Why it is a type and not a `log::warn!`
///
/// `log::` is unreachable in a shipped build — `load`'s own invalid-file arm
/// says so and routes its message to `crate::app_log` instead. A salvage that
/// only warned through `log::` would be invisible to the user whose table just
/// disappeared. The flag rides on the value so `apply_to_state` can put a line
/// in `rejected`, which is where every other refused setting is reported and
/// what the app log prints. A thread-local or a global would have done the
/// same job and coupled the deserialize to the apply by timing rather than by
/// data.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Salvaged<T> {
    value: T,
    salvaged: bool,
}

impl<T> Salvaged<T> {
    /// A value that came from somewhere other than the file — `from_state`,
    /// `Settings::default` — and so was never at risk of being salvaged.
    pub fn new(value: T) -> Salvaged<T> {
        Salvaged {
            value,
            salvaged: false,
        }
    }

    /// Whether the file's own value was refused and this default stood in.
    pub fn was_salvaged(&self) -> bool {
        self.salvaged
    }
}

impl<T> std::ops::Deref for Salvaged<T> {
    type Target = T;

    fn deref(&self) -> &T {
        &self.value
    }
}

/// The wrapper is invisible on the wire: what is written back is the value.
impl<T: Serialize> Serialize for Salvaged<T> {
    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        self.value.serialize(serializer)
    }
}

impl<'de, T: serde::de::DeserializeOwned + Default> Deserialize<'de> for Salvaged<T> {
    fn deserialize<D: serde::Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        // Settings are JSON only, so the value is always representable; taking
        // it as a `Value` first is what makes the salvage possible at all — a
        // failed typed deserialize has already consumed the deserializer.
        let raw = serde_json::Value::deserialize(deserializer)?;
        match serde_json::from_value(raw) {
            Ok(value) => Ok(Salvaged {
                value,
                salvaged: false,
            }),
            Err(e) => {
                log::warn!("settings: a block did not parse ({e}) — using its defaults");
                Ok(Salvaged {
                    value: T::default(),
                    salvaged: true,
                })
            }
        }
    }
}

pub const DEFAULT_TRADE_STALE_WARN_SECS: u32 = 120;
pub const DEFAULT_TRADE_STALE_CRITICAL_SECS: u32 = 600;
pub const DEFAULT_TRADE_AUTO_REFRESH_SECS: u32 = 900;

/// These per-window settings are legacy and unread since POE-231/POE-232.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct OverlaySettings {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
    pub enabled: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct WindowSettings {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
    pub maximized: bool,
}

/// Server base used until settings.json supplies one: the build's
/// `POE_SERVER_URL`, else the local dev host.
pub const DEFAULT_SERVER_URL: &str = match option_env!("POE_SERVER_URL") {
    Some(url) => url,
    None => "https://profitofexile.localhost",
};

/// The one read of the runtime server base for native callers, without
/// trailing slashes so `format!("{base}/api/...")` never yields `//api`.
pub fn server_base(state: &crate::AppState) -> String {
    with_server_base(state, str::to_string)
}

/// Runs `f` on the normalised server base while the URL owner stays locked,
/// for a caller whose decision must not race a `set_server_url` write.
pub fn with_server_base<R>(state: &crate::AppState, f: impl FnOnce(&str) -> R) -> R {
    let held = state.server_url.lock().unwrap_or_else(|e| e.into_inner());
    f(held.trim_end_matches('/'))
}

impl Default for Settings {
    fn default() -> Self {
        Self {
            boss_loot: Default::default(),
            read_hotkey: Salvaged::new(Default::default()),
            exchange_read: Salvaged::new(Default::default()),
            overlay_dismiss: Salvaged::new(Default::default()),
            number_format: None,
            client_txt_path: crate::detect_client_txt_path(),
            server_url: String::from(DEFAULT_SERVER_URL),
            window: None,
            sidebar_open: true,
            comparator_overlay: None,
            compass_overlay: None,
            pathstrip_overlay: None,
            timer_overlay: None,
            mercenary_overlay: None,
            lab_overlays_enabled: true,
            trade: TradeSettings::default(),
            compass: CompassSettings::default(),
            timer_bg_opacity: None,
            timer_text_stroke: None,
            lab: LabSettings::default(),
            ui_prefs: std::collections::HashMap::new(),
            modules: std::collections::HashMap::new(),
            temple_profile: Default::default(),
            temple_config: Default::default(),
            temple_preset: Salvaged::new(Default::default()),
            temple_custom: Salvaged::new(Default::default()),
            // `None`, not the empty list: never written is what the one-time
            // migration from the `mercSourcesOff` preference keys on.
            merc_sources_off: None,
            merc_trade_auto: default_merc_trade_auto(),
            merc_tier_floor: default_merc_tier_floor(),
            screen_scale: None,
            // Empty, not a seeded map of the shipped defaults: an unconfigured
            // widget must render at whatever the registry ships TODAY, and
            // writing today's numbers into the file would pin a user to them
            // the way an unchosen module default would (see `modules`).
            widgets: std::collections::BTreeMap::new(),
            ocr_regions: Default::default(),
            webview_gpu_disabled: false,
            proxy_url: String::new(),
            proxy_trade: default_proxy_trade(),
            privacy_accepted_revision: None,
        }
    }
}

/// Get the settings file path inside the Tauri app data directory.
pub fn settings_path_pub(app: &tauri::AppHandle) -> Option<PathBuf> {
    settings_path(app)
}

fn settings_path(app: &tauri::AppHandle) -> Option<PathBuf> {
    let dir = match app.path().app_data_dir() {
        Ok(d) => d,
        Err(e) => {
            log::error!("Cannot resolve app data directory: {}", e);
            return None;
        }
    };
    if let Err(e) = fs::create_dir_all(&dir) {
        log::error!("Cannot create settings directory {:?}: {}", dir, e);
        return None;
    }
    Some(dir.join(SETTINGS_FILENAME))
}

/// Serialises every read-modify-write of the settings file in this process.
/// Unlocked reads stay safe because `save_to` replaces the file by rename.
static WRITE_LOCK: Mutex<()> = Mutex::new(());
static TEMP_SEQ: AtomicU64 = AtomicU64::new(0);

/// Why `load_from` produced no settings.
#[derive(Debug)]
pub enum LoadError {
    NotFound,
    Read(std::io::Error),
    Parse(serde_json::Error),
}

/// Why `save_to` left the file unchanged; `Display` is the logged message.
#[derive(Debug)]
pub enum SaveError {
    Serialize(serde_json::Error),
    Write(PathBuf, std::io::Error),
    Rename(PathBuf, std::io::Error),
    /// The existing file cannot be read or is not JSON, so it is left as is.
    Unreadable(PathBuf),
}

impl std::fmt::Display for SaveError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            SaveError::Serialize(e) => write!(f, "Failed to serialize settings: {}", e),
            SaveError::Write(tmp, e) => write!(f, "Failed to write settings to {:?}: {}", tmp, e),
            SaveError::Rename(path, e) => {
                write!(f, "Failed to move settings into place at {:?}: {}", path, e)
            }
            SaveError::Unreadable(path) => write!(
                f,
                "Settings not saved: the settings file at {:?} cannot be read, so it is left untouched",
                path
            ),
        }
    }
}

/// Why the settings file's contents cannot be known.
enum UnknownSettings {
    Unreadable,
    NotJson,
}

/// The settings file at `path` as JSON; `Ok(None)` when there is none.
fn settings_json_at(path: &Path) -> Result<Option<serde_json::Value>, UnknownSettings> {
    match fs::read_to_string(path) {
        Ok(contents) => serde_json::from_str(&contents).map(Some).map_err(|_| UnknownSettings::NotJson),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(_) => Err(UnknownSettings::Unreadable),
    }
}

fn load_from(path: &Path) -> Result<Settings, LoadError> {
    match fs::read_to_string(path) {
        Ok(contents) => serde_json::from_str::<Settings>(&contents).map_err(LoadError::Parse),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Err(LoadError::NotFound),
        Err(e) => Err(LoadError::Read(e)),
    }
}

/// A temp name no other call in any process shares, so concurrent saves never
/// write into each other's temp file.
fn temp_path_for(path: &Path) -> PathBuf {
    let seq = TEMP_SEQ.fetch_add(1, Ordering::Relaxed);
    let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
    path.with_file_name(format!("{}.{}.{}.tmp", name, std::process::id(), seq))
}

fn save_to(path: &Path, settings: &Settings) -> Result<(), SaveError> {
    let json = serde_json::to_string_pretty(settings).map_err(SaveError::Serialize)?;
    // Write-temp-then-rename: a plain fs::write leaves a truncated
    // settings file if the process dies mid-write, and this path runs
    // on every persisted preference change, not just discrete toggles.
    let tmp = temp_path_for(path);
    if let Err(e) = fs::write(&tmp, &json) {
        let _ = fs::remove_file(&tmp);
        return Err(SaveError::Write(tmp, e));
    }
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(SaveError::Rename(path.to_path_buf(), e));
    }
    Ok(())
}

/// Locked read-modify-write: `resolve` turns the load result into the current
/// settings, `f` returns the settings to store. A file that exists but cannot
/// be read or is not JSON is left untouched: overwriting it with defaults
/// would drop a saved proxy nobody can see and unblock the next launch.
pub(crate) fn update_at(
    path: &Path,
    resolve: impl FnOnce(Result<Settings, LoadError>) -> Settings,
    f: impl FnOnce(&Settings) -> Settings,
) -> Result<(), SaveError> {
    update_at_committing(path, resolve, f, || {})
}

/// Commit the in-memory candidate after the file write, while whole-file
/// writers are still excluded by WRITE_LOCK.
pub(crate) fn update_at_committing(
    path: &Path,
    resolve: impl FnOnce(Result<Settings, LoadError>) -> Settings,
    f: impl FnOnce(&Settings) -> Settings,
    on_ok: impl FnOnce(),
) -> Result<(), SaveError> {
    let _guard = WRITE_LOCK.lock().unwrap_or_else(|e| e.into_inner());
    if settings_json_at(path).is_err() {
        return Err(SaveError::Unreadable(path.to_path_buf()));
    }
    let existing = resolve(load_from(path));
    save_to(path, &f(&existing))?;
    on_ok();
    Ok(())
}

/// The AppHandle layer's reading of a load result, with its log lines.
fn resolve_loaded(app: &tauri::AppHandle, path: &Path, loaded: Result<Settings, LoadError>) -> Settings {
    match loaded {
        Ok(s) => {
            log::info!("Settings loaded from {:?}", path);
            s
        }
        Err(LoadError::Parse(e)) => {
            log::warn!("Settings file invalid, using defaults: {}", e);
            // `log::` is unreachable in a shipped build; this discards
            // every stored preference, so it must reach the app log.
            crate::app_log(
                app,
                format!("Settings file invalid — ALL settings reset to defaults: {}", e),
            );
            Settings::default()
        }
        Err(LoadError::NotFound) => {
            log::info!("No settings file found, using defaults");
            Settings::default()
        }
        Err(LoadError::Read(e)) => {
            log::error!("Failed to read settings file {:?}: {} — using defaults", path, e);
            Settings::default()
        }
    }
}

/// Load settings from disk. Returns defaults if file doesn't exist or is invalid.
pub fn load(app: &tauri::AppHandle) -> Settings {
    let path = match settings_path(app) {
        Some(p) => p,
        None => return Settings::default(),
    };
    resolve_loaded(app, &path, load_from(&path))
}

/// The only way to write the settings file: `f` gets the stored settings and
/// returns what to store, under a process-wide lock. The lock is not
/// reentrant, so `f` must not call `load`, `update` or `persist_settings`.
pub fn update(app: &tauri::AppHandle, f: impl FnOnce(&Settings) -> Settings) {
    let path = match settings_path(app) {
        Some(p) => p,
        None => return,
    };
    if let Err(e) = update_at(&path, |loaded| resolve_loaded(app, &path, loaded), f) {
        log::error!("{}", e);
        crate::app_log(app, e.to_string());
    }
}

/// Build a Settings struct from the current AppState.
pub fn from_state(state: &crate::AppState) -> Settings {
    let boss_loot = state.loot.settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let number_format = *state.loot.number_format.lock().unwrap_or_else(|e| e.into_inner());
    let read_hotkey = state.read_hotkey.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let exchange_read = state.exchange_read.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let overlay_dismiss = state.overlay_dismiss.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let temple = state.temple_state.settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    // Bound HERE rather than inside the struct literal below: a temporary
    // guard in a literal lives to the end of the whole statement, and this
    // mutex is one of the module-owned ones that are taken alone (see
    // modules.rs "Lock order"). `ScreenSlice` is `Copy`, so the deref copies.
    let screen = *state.screen.lock().unwrap_or_else(|e| e.into_inner());
    // Bound here rather than in the struct literal below, for the same reason
    // `screen` is: a guard created inside a struct literal lives to the end of
    // the whole statement, and this one is taken alone (modules.rs "Lock
    // order").
    let owner_modules = state.modules_enabled.lock().unwrap_or_else(|e| e.into_inner()).clone();
    // Bound here for the same reason; each taken alone.
    let trade = state.trade_settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let compass = state.compass_settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let lab = state.lab_settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let ocr_regions = *state.ocr_regions.lock().unwrap_or_else(|e| e.into_inner());
    Settings {
        boss_loot,
        read_hotkey: Salvaged::new(read_hotkey),
        exchange_read: Salvaged::new(exchange_read),
        overlay_dismiss: Salvaged::new(overlay_dismiss),
        number_format: Some(number_format),
        client_txt_path: state.client_txt_path.lock().unwrap_or_else(|e| e.into_inner()).clone(),
        server_url: state.server_url.lock().unwrap_or_else(|e| e.into_inner()).clone(),
        window: None, // Window settings are saved separately on close, not from AppState
        sidebar_open: *state.sidebar_open.lock().unwrap_or_else(|e| e.into_inner()),
        comparator_overlay: None, // Overlay settings saved separately, not from AppState
        compass_overlay: None,    // Overlay settings saved separately, not from AppState
        pathstrip_overlay: None,  // Overlay settings saved separately, not from AppState
        timer_overlay: None,     // Overlay settings saved separately, not from AppState
        mercenary_overlay: None, // Overlay settings saved separately, not from AppState
        lab_overlays_enabled: *state.lab_overlays_enabled.lock().unwrap_or_else(|e| e.into_inner()),
        trade,
        compass,
        timer_bg_opacity: None,    // Appearance settings saved separately, not from AppState
        timer_text_stroke: None,   // Appearance settings saved separately, not from AppState
        lab,
        ui_prefs: state.ui_prefs.lock().unwrap_or_else(|e| e.into_inner()).clone(),
        // Delta only — the owner map holds every registry id, but persisting
        // unchosen defaults would pin them forever (see modules.rs).
        modules: crate::modules::persistable_modules(&owner_modules, &crate::modules::module_lifecycles()),
        // One AppState Mutex, two settings fields: the aggregate is what the
        // loop and the commands share, but splitting it on disk keeps a
        // hand-edited file readable and lets one bad field default on its own.
        temple_profile: temple.profile,
        temple_config: temple.config,
        temple_preset: Salvaged::new(temple.preset),
        temple_custom: Salvaged::new(temple.custom),
        // Written from the owner, so the first save after the migration turns
        // the `None` that keeps re-reading the old preference into a real
        // value — which is what ends the migration.
        merc_sources_off: Some(
            state.merc.sources_off.lock().unwrap_or_else(|e| e.into_inner()).clone(),
        ),
        merc_trade_auto: *state.merc.trade_auto.lock().unwrap_or_else(|e| e.into_inner()),
        merc_tier_floor: *state.merc.tier_floor.lock().unwrap_or_else(|e| e.into_inner()),
        // Read here, like every other owner-held field and for the same reason:
        // `persist_settings` rewrites the WHOLE file from this function and
        // `Settings` has no `skip_serializing_if`, so a field not read here is
        // nulled by the next save from any unrelated command. What is
        // persistable at all is `ScreenScaleSetting::from_slice`'s call.
        //
        // Unlike every other field here this projection is LOSSY — an
        // OCR-derived slice maps to `None` — so a `None` from this line means
        // "nothing to write", never "erase what is stored".
        // [`preserve_screen_scale`] is the half that says so, and
        // `persist_settings` runs it over this struct before the write.
        screen_scale: screen.as_ref().and_then(ScreenScaleSetting::from_slice),
        // Owned by an AppState mutex, so it is read HERE and not carried
        // forward by `persist_overlay_settings` — the owner is what
        // `set_widget_geometry` just wrote to, and the file is the stale copy.
        widgets: state.widgets.lock().unwrap_or_else(|e| e.into_inner()).clone(),
        ocr_regions,
        webview_gpu_disabled: false, // File-owned, carried by persist_overlay_settings
        proxy_url: String::new(),    // File-owned, carried by persist_overlay_settings
        proxy_trade: default_proxy_trade(), // File-owned, carried by persist_overlay_settings
        privacy_accepted_revision: None,    // File-owned, carried by persist_overlay_settings
    }
}

/// Apply loaded settings to AppState.
///
/// Returns one ready-to-log line per value this build refused, in the order the
/// fields are applied. Empty on a clean load, which is the common case.
///
/// A fallback that leaves no trace is the failure mode this return value
/// exists for: the file still says `apex_score: NaN`, the module runs on the
/// Rush, and nothing anywhere tells the user which of the two they are looking
/// at. There is no error channel here — a rejected value must not become the
/// running one and a rejected value must not fail the whole load either — so
/// the rejections come back as text and the caller logs them.
#[must_use = "a silent settings rejection is the bug this return value exists to prevent"]
pub fn apply_to_state(settings: &Settings, state: &crate::AppState) -> Vec<String> {
    let mut rejected: Vec<String> = Vec::new();
    let boss_loot = match settings.boss_loot.validate() {
        Ok(()) => settings.boss_loot.clone(),
        Err(reason) => { rejected.push(format!("boss loot settings: {reason}; using defaults")); Default::default() }
    };
    let read_hotkey = match settings
        .read_hotkey
        .validate()
        .and_then(|()| crate::read_hotkey::apart_from_boss_loot(&settings.read_hotkey.shortcut, &boss_loot))
    {
        Ok(()) if !settings.read_hotkey.was_salvaged() => (*settings.read_hotkey).clone(),
        result => {
            let reason = result.err().unwrap_or_else(|| "did not parse".into());
            let fallback = crate::read_hotkey::fallback_apart_from(&boss_loot);
            rejected.push(format!("read screen shortcut: {reason}; using key {}", fallback.shortcut.key));
            fallback
        }
    };
    let exchange_read = match settings.exchange_read.validate()
        .and_then(|()| settings.exchange_read.apart_from(&read_hotkey.shortcut, &boss_loot))
    {
        Ok(()) if !settings.exchange_read.was_salvaged() => (*settings.exchange_read).clone(),
        result => {
            let reason = result.err().unwrap_or_else(|| "did not parse".into());
            let fallback = crate::exchange_read::fallback_apart_from(&read_hotkey.shortcut, &boss_loot);
            rejected.push(format!("read exchange shortcut: {reason}; using key {}", fallback.shortcut.key));
            fallback
        }
    };
    *state.loot.settings.lock().unwrap_or_else(|e| e.into_inner()) = boss_loot;
    *state.read_hotkey.lock().unwrap_or_else(|e| e.into_inner()) = read_hotkey;
    *state.exchange_read.lock().unwrap_or_else(|e| e.into_inner()) = exchange_read;
    let overlay_dismiss = match settings.overlay_dismiss.validate() {
        Ok(()) if !settings.overlay_dismiss.was_salvaged() => (*settings.overlay_dismiss).clone(),
        result => {
            let reason = result.err().unwrap_or_else(|| "did not parse".into());
            rejected.push(format!("overlay dismissal settings: {reason}; using defaults"));
            Default::default()
        }
    };
    *state.overlay_dismiss.lock().unwrap_or_else(|e| e.into_inner()) = overlay_dismiss;
    *state.loot.number_format.lock().unwrap_or_else(|e| e.into_inner()) =
        crate::loot_capture::NumberFormat::migrate(settings.number_format, settings.ui_prefs.get("numberFormat"));
    *state.client_txt_path.lock().unwrap_or_else(|e| e.into_inner()) = settings.client_txt_path.clone();
    *state.server_url.lock().unwrap_or_else(|e| e.into_inner()) = settings.server_url.clone();
    *state.sidebar_open.lock().unwrap_or_else(|e| e.into_inner()) = settings.sidebar_open;
    *state.trade_settings.lock().unwrap_or_else(|e| e.into_inner()) = settings.trade.clone();
    *state.compass_settings.lock().unwrap_or_else(|e| e.into_inner()) = settings.compass.clone();
    *state.lab_overlays_enabled.lock().unwrap_or_else(|e| e.into_inner()) = settings.lab_overlays_enabled;
    *state.lab_settings.lock().unwrap_or_else(|e| e.into_inner()) = settings.lab.clone();
    *state.ui_prefs.lock().unwrap_or_else(|e| e.into_inner()) = settings.ui_prefs.clone();
    // Widget placements, straight through: unlike `modules` there is no
    // registry default to overlay here — a widget with no entry renders at the
    // shipped CSS default the frontend registry holds, and an entry for a
    // widget this build does not declare is simply never looked up.
    *state.widgets.lock().unwrap_or_else(|e| e.into_inner()) = settings.widgets.clone();
    *state.ocr_regions.lock().unwrap_or_else(|e| e.into_inner()) = settings.ocr_regions;
    // The owner map holds the EFFECTIVE state, not the persisted delta:
    // registry defaults overlaid with what the user chose (see modules.rs).
    *state.modules_enabled.lock().unwrap_or_else(|e| e.into_inner()) =
        crate::modules::effective_modules(&settings.modules, &crate::modules::module_lifecycles());
    // The two temple fields recombine into the one Mutex the module reads. A
    // profile from a file this build would reject falls back to the default
    // rather than poisoning every later ranking — and says so, through
    // `rejected`, because the file and the running value now disagree.
    //
    // The Custom TABLE is the one exception, and POE-257 is why: it is 25
    // independent numbers, not one profile, so a single malformed entry costs
    // its own room and the other 24 load. `TempleCustomSettings::overrides`
    // owns that rule and names every entry it refused; the warnings join the
    // same `rejected` list, so the disagreement between the file and the
    // running value is reported either way.
    //
    // What is STORED is the salvaged table, not the file's own (POE-259). The
    // echo the editor reads is this value, and the editor writes back a whole
    // table — so a raw bad entry, or a rate this build cannot apply, would be
    // handed straight to `TempleCustomSettings::validate`, which refuses the
    // write over a value the player is not editing and cannot see. The rule
    // for both halves is `TempleCustomSettings::salvaged`, which is also where
    // the trade-off is written down: what it changed, having been reported
    // here, does not survive the next save.
    //
    // The warnings are about a table that may not be the one in force, so each
    // one says which it is rather than being suppressed. Suppressing them
    // would hide a fault in a file the player is expected to hand-edit — they
    // would fix nothing, switch to Custom, and meet the same broken entry with
    // no history; and the repo's visibility rule is that a flag is added, never
    // that a finding is hidden.
    // A block the file could not state at all is reported before the finer
    // refusals inside it: the user has lost a whole table, not one entry, and
    // `log::` cannot tell them (see `Salvaged`).
    if settings.temple_custom.was_salvaged() {
        rejected.push(
            "temple custom table was not a table; using defaults (the shipped rates, no overrides)"
                .to_string(),
        );
    }
    if settings.temple_preset.was_salvaged() {
        rejected.push("temple preset was not a known preset; using Default".to_string());
    }
    let in_force = *settings.temple_preset == crate::temple::preset::Preset::Custom;
    let (accepted_table, warnings) = settings.temple_custom.salvaged();
    for warning in warnings {
        rejected.push(if in_force {
            warning
        } else {
            format!("(Custom table, not in force) {warning}")
        });
    }
    *state.temple_state.settings.lock().unwrap_or_else(|e| e.into_inner()) =
        crate::temple::slice::TempleSettings {
            profile: match settings.temple_profile.validate() {
                Ok(()) => settings.temple_profile.clone(),
                Err(why) => {
                    rejected.push(format!(
                        "temple settings: profile rejected ({why}), using default"
                    ));
                    Default::default()
                }
            },
            config: settings.temple_config.clone(),
            preset: *settings.temple_preset,
            custom: accepted_table,
        };

    // The enabled-guide set (POE-199), with its one-time migration from the
    // ADR-013 preference. A stored id this build does not know is dropped
    // rather than failing the load, and says so — the file and the running
    // value now disagree, which is exactly what `rejected` is for.
    {
        let legacy = settings
            .ui_prefs
            .get(crate::mercenary::sources::LEGACY_PREF_KEY);
        let (accepted, refused) = crate::mercenary::sources::migrate_sources_off(
            settings.merc_sources_off.as_ref(),
            legacy,
        );
        for id in refused {
            rejected.push(format!(
                "merc settings: {id:?} is not a guide, ignoring it in the off-list"
            ));
        }
        *state.merc.sources_off.lock().unwrap_or_else(|e| e.into_inner()) = accepted;
    }

    // The trade auto-search (POE-202). The floor is CLAMPED rather than
    // refused: a file holding a tier that is not a tier still describes a user
    // who wants loosening, and failing the load over it would take every other
    // preference in the file with it.
    //
    // Clamped to the nearest legal tier and NOT reset to the default: 0 is a
    // user asking for the loosest search there is, and answering it with 3 —
    // the tightest — inverts what the file says. Reported either way, because
    // the file and the running value now disagree.
    *state.merc.trade_auto.lock().unwrap_or_else(|e| e.into_inner()) = settings.merc_trade_auto;
    *state.merc.tier_floor.lock().unwrap_or_else(|e| e.into_inner()) =
        match crate::mercenary::validate_tier_floor(settings.merc_tier_floor) {
            Ok(floor) => floor,
            Err(why) => {
                let clamped = settings.merc_tier_floor.clamp(1, 3);
                rejected.push(format!("merc settings: {why}, using {clamped}"));
                clamped
            }
        };

    // The remembered screen scale (POE-214 D2), loaded under `Remembered` so a
    // consumer can see it was not measured this run. Numbers that cannot
    // describe a screen are refused rather than loaded — and REPORTED, because
    // the file and the running value now disagree (see `is_sane`).
    //
    // **No prune here, and this is the deliberate half of it.** A value stored
    // at another monitor's size is left in place: `apply_to_state` has no
    // `AppHandle`, so the primary monitor's size is not cheaply known at this
    // seam, and inventing a lock order to go and get one would cost more than
    // the staleness does. The merc tick is the cure — `ssot::accepts` takes
    // every frame fit, so the first frame measurement of the real screen
    // overwrites this seed outright, whatever its dims were. A session that
    // never measures (merc module off) therefore runs on a `remembered` label,
    // which is exactly what that label is for: a consumer that cannot afford a
    // stale screen weighs the label and waits for a measurement.
    let remembered = match settings.screen_scale {
        Some(s) if !s.is_sane() => {
            rejected.push(format!(
                "screen scale: {}x{} at ui_scale {} is not a screen, ignoring it",
                s.width, s.height, s.ui_scale
            ));
            None
        }
        other => other.map(|s| s.to_slice()),
    };
    *state.screen.lock().unwrap_or_else(|e| e.into_inner()) = remembered;

    // Seed the slice's settings echo, so the page and the overlay render the
    // persisted flags and profile from the first poll — including while the
    // module is OFF and no loop will ever publish them. Taken from the owner
    // just written rather than from `settings`, so a rejected value is echoed
    // as the one actually in force. The `temple_state.settings` guard is released
    // before `temple` is taken; nothing else locks the two together.
    let temple = state.temple_state.settings.lock().unwrap_or_else(|e| e.into_inner()).clone();
    {
        let mut slice = state.temple.lock().unwrap_or_else(|e| e.into_inner());
        slice.config = temple.config;
        slice.consolidation_glosses = Some(crate::temple::facts::consolidation_glosses());
        slice.profile = temple.profile;
    }

    rejected
}

/// Keep the stored screen scale when this session has nothing to replace it
/// with (POE-214 WI-B2).
///
/// [`from_state`]'s screen-scale projection is the one lossy field in it: an
/// `MercOcr` slice maps to `None` (see [`ScreenScaleSetting::from_slice`]), and
/// `crate::persist_settings` rewrites the whole file, so without this merge the
/// first OCR-only tick would null a remembered measurement on the next save
/// from ANY of the 33 unrelated commands — silently, and precisely for the
/// users whose frame fit never lands.
///
/// The label is what makes the merge correct rather than merely convenient:
/// `Remembered` says "not measured this run", so a live OCR estimate does not
/// falsify the frame measurement that produced the stored number — it just
/// fails to improve on it.
///
/// Deliberately NOT folded into [`persist_overlay_settings`]: that function's
/// contract is fields no `AppState` mutex owns, and `state.screen` owns this
/// one. A measurement DOES win — a `MercFrame` slice makes `from_slice` return
/// `Some`, so `target.screen_scale` is already filled and this leaves it alone,
/// whatever dimensions the stored value had (a frame measurement always
/// replaces — `ssot::accepts` — which is also why no separate stale-dimensions
/// prune exists; see `apply_to_state`).
///
/// A stored value that cannot describe a screen is dropped rather than carried
/// forward — the same [`ScreenScaleSetting::is_sane`] gate `apply_to_state`
/// refused it by, so a save does not write a hand-edited `0` back out after the
/// load already rejected it.
pub fn preserve_screen_scale(existing: &Settings, target: &mut Settings) {
    if target.screen_scale.is_none() {
        target.screen_scale = existing.screen_scale.filter(|stored| stored.is_sane());
    }
}

/// Write settings with the remembered screen scale explicitly EMPTIED
/// (POE-227) — the one save path [`preserve_screen_scale`] does not run on.
///
/// `crate::persist_settings` cannot express this. Its merge exists because
/// [`from_state`]'s projection is lossy, so it reads an empty projection as
/// "this session has nothing to write" and restores the stored value — which is
/// exactly the shape a deliberate drop has. A caller that cleared
/// `AppState.screen` and then called `persist_settings` would get the stale
/// value back on disk and, on the next start, back in the owner.
///
/// Everything else about the write is `persist_settings`': the whole file is
/// rebuilt from [`from_state`], and [`persist_overlay_settings`] carries the
/// window/overlay rows no `AppState` mutex owns. Only the screen-scale merge is
/// left out.
///
/// The caller is expected to have cleared the owner first — this does not clear
/// it, so that the two SSOT writes ([`crate::ssot::drop_if_mismatched`] and
/// [`crate::ssot::geometry_recalibrate`]) keep the lock-then-drop-then-write
/// shape the rest of the module uses.
pub fn persist_forgetting_screen_scale(app: &tauri::AppHandle) {
    update(app, |existing| {
        let mut target = {
            let state = app.state::<crate::AppState>();
            from_state(&state)
        };
        forget_screen_scale(existing, &mut target);
        target
    });
}

/// The save-time composition a deliberate drop uses — [`preserve_screen_scale`]'s
/// opposite number, and everything about the write that is a DECISION.
///
/// Extracted from [`persist_forgetting_screen_scale`] with no `AppHandle` so
/// both halves are unit-testable: that the stored measurement is emptied rather
/// than merged back, and that emptying it does not also empty the rows no
/// `AppState` mutex owns.
fn forget_screen_scale(existing: &Settings, target: &mut Settings) {
    // Not `preserve_screen_scale`. That merge reads an empty projection as
    // "this session measured nothing" and restores the stored value — which is
    // indistinguishable, from inside the merge, from a caller that has just
    // decided to throw it away.
    target.screen_scale = None;
    // Everything `crate::persist_settings` carries forward is still carried
    // forward: dropping the geometry must not also drop the window position and
    // the five overlay rects, which `from_state` deliberately leaves `None`.
    persist_overlay_settings(existing, target);
}

/// The merge every whole-file rebuild from `from_state` applies against the
/// stored file: the remembered screen scale, then the rows no AppState mutex
/// owns.
pub fn merge_stored_rows(existing: &Settings, target: &mut Settings) {
    preserve_screen_scale(existing, target);
    persist_overlay_settings(existing, target);
}

/// The window-close save: the stored-row merge, then this session's window,
/// set last so the merge cannot restore the stored one.
pub fn close_save_settings(existing: &Settings, from_state: Settings, window: WindowSettings) -> Settings {
    let mut target = from_state;
    merge_stored_rows(existing, &mut target);
    target.window = Some(window);
    target
}

/// Copy overlay/window settings from existing file into the new settings struct.
/// These fields are not owned by AppState and must survive unrelated saves.
pub fn persist_overlay_settings(existing: &Settings, target: &mut Settings) {
    target.window = existing.window.clone();
    target.comparator_overlay = existing.comparator_overlay.clone();
    target.compass_overlay = existing.compass_overlay.clone();
    target.pathstrip_overlay = existing.pathstrip_overlay.clone();
    target.timer_overlay = existing.timer_overlay.clone();
    target.mercenary_overlay = existing.mercenary_overlay.clone();
    target.timer_bg_opacity = existing.timer_bg_opacity;
    target.timer_text_stroke = existing.timer_text_stroke;
    target.webview_gpu_disabled = existing.webview_gpu_disabled;
    target.proxy_url = existing.proxy_url.clone();
    target.proxy_trade = existing.proxy_trade;
    target.privacy_accepted_revision = existing.privacy_accepted_revision;
}

/// The notice revision the settings file at `path` records as accepted, read
/// narrowly like [`proxy_config_at`]. No path, no file, an unreadable or
/// non-JSON file, or a missing or malformed field all read as `None`: the
/// notice shows again.
pub fn privacy_accepted_revision_at(path: Option<&Path>) -> Option<u32> {
    let json = settings_json_at(path?).ok()??;
    json.get("privacy_accepted_revision")?.as_u64()?.try_into().ok()
}

/// The proxy the settings file at `path` asks for, read narrowly so an
/// unrelated bad field does not matter. No file (or no path) is a fresh
/// install: direct. A file whose proxy cannot be known, or a saved proxy that
/// cannot be used, blocks every transport.
pub fn proxy_config_at(path: Option<&Path>) -> crate::http::ProxyConfig {
    use crate::http::{ProxyConfig, ProxyMode, ProxyUrl};
    let Some(path) = path else { return ProxyConfig::none() };
    let json = match settings_json_at(path) {
        Ok(Some(json)) => json,
        Ok(None) => return ProxyConfig::none(),
        Err(UnknownSettings::Unreadable) => {
            return ProxyConfig { mode: ProxyMode::blocked("The settings file could not be read, so the saved proxy is unknown"), trade: true }
        }
        Err(UnknownSettings::NotJson) => {
            return ProxyConfig { mode: ProxyMode::blocked("The settings file is not valid JSON, so the saved proxy is unknown"), trade: true }
        }
    };
    let mode = match json.get("proxy_url") {
        None => ProxyMode::Direct,
        Some(serde_json::Value::String(raw)) => match ProxyUrl::parse(raw) {
            Ok(None) => ProxyMode::Direct,
            Ok(Some(proxy)) => ProxyMode::Via(proxy),
            Err(e) => ProxyMode::blocked(&format!("The saved proxy is unusable: {e}")),
        },
        Some(_) => ProxyMode::blocked("The saved proxy is not text"),
    };
    let trade = json.get("proxy_trade").and_then(serde_json::Value::as_bool).unwrap_or_else(default_proxy_trade);
    ProxyConfig { mode, trade }
}

/// Whether the settings file at `path` asks for GPU-free webview rendering.
///
/// Runs before the app handle exists, so it cannot report: a missing or
/// invalid file reads as off here and [`load`] logs it moments later.
pub fn webview_gpu_disabled_in(path: &std::path::Path) -> bool {
    fs::read_to_string(path)
        .ok()
        .and_then(|contents| serde_json::from_str::<Settings>(&contents).ok())
        .is_some_and(|s| s.webview_gpu_disabled)
}

/// The settings file's path for an app `identifier`, resolved without an app
/// handle — the same Roaming directory `app_data_dir` returns on Windows.
/// `None` elsewhere: only WebView2 reads the flag it decides.
pub fn settings_path_before_app(identifier: &str) -> Option<PathBuf> {
    if cfg!(windows) {
        std::env::var_os("APPDATA").map(|dir| PathBuf::from(dir).join(identifier).join(SETTINGS_FILENAME))
    } else {
        None
    }
}

#[cfg(test)]
pub(crate) mod tests {
    #[test]
    fn boss_loot_settings_survive_unrelated_writes_and_echo_through_ssot() {
        use crate::loot_capture::{LootLayout, NumberFormat};
        use crate::read_hotkey::Shortcut;
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.boss_loot.layout = LootLayout::List;
        settings.boss_loot.auto_save_seconds = 30;
        settings.boss_loot.not_counted.push("Metadata/Items/MapFragments/AbyssPinnacleKeyGhastly".into());
        settings.boss_loot.capture_shortcut = Shortcut { key: 66, ctrl: true, shift: false, alt: false };
        settings.ui_prefs.insert("numberFormat".into(), "comma".into());
        assert!(apply_to_state(&settings, &state).is_empty());
        *state.sidebar_open.lock().unwrap() = false;
        let persisted = from_state(&state);
        let loaded: Settings = serde_json::from_str(&serde_json::to_string(&persisted).unwrap()).unwrap();
        assert_eq!(loaded.boss_loot, settings.boss_loot);
        assert_eq!(loaded.number_format, Some(NumberFormat::Comma));
        let snapshot = crate::ssot::build_snapshot(&state);
        let json = serde_json::to_value(snapshot).unwrap();
        assert_eq!(json["bossLoot"]["settings"]["layout"], "list");
        assert_eq!(json["bossLoot"]["settings"]["autoSaveSeconds"], 30);
        assert_eq!(json["bossLoot"]["settings"]["captureShortcut"]["key"], 66);
        assert_eq!(json["bossLoot"]["settings"]["notCounted"], serde_json::json!(["Communion Support", "Metadata/Items/MapFragments/AbyssPinnacleKeyGhastly"]));
        assert_eq!(json["bossLoot"]["numberFormat"], "comma");
    }
    #[test]
    fn ssot_number_format_migrates_only_once() {
        use crate::loot_capture::NumberFormat;
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.ui_prefs.insert("numberFormat".into(), "space".into());
        assert!(apply_to_state(&settings, &state).is_empty());
        let mut saved = from_state(&state);
        saved.ui_prefs.insert("numberFormat".into(), "comma".into());
        assert!(apply_to_state(&saved, &state).is_empty());
        assert_eq!(crate::ssot::build_snapshot(&state).boss_loot.number_format, NumberFormat::Space);
    }
    #[test]
    fn boss_loot_bad_settings_report_rejection_without_erasing_other_settings() {
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.boss_loot.auto_save_seconds = 1;
        settings.sidebar_open = false;
        assert!(apply_to_state(&settings, &state).iter().any(|line| line.contains("boss loot")));
        assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 10);
        assert!(!from_state(&state).sidebar_open);
    }

    #[test]
    fn dismissal_settings_survive_restart_and_echo_through_ssot() {
        let dir = fresh_test_dir("dismissal_restart");
        let path = dir.join(SETTINGS_FILENAME);
        let before = test_app_state();
        let custom: crate::overlay_dismiss::DismissSettings = serde_json::from_value(serde_json::json!({
            "timeoutSeconds": 20,
            "shortcut": {"key": 82, "shift": false, "ctrl": true, "alt": false},
            "overlays": {"temple.offers": {"timeout": {"override": 5}, "shortcut": "inherit"}}
        })).unwrap();
        crate::overlay_dismiss::store_settings(&before, custom.clone()).unwrap();
        save_to(&path, &from_state(&before)).unwrap();
        let after = test_app_state();
        assert!(apply_to_state(&load_from(&path).unwrap(), &after).is_empty());
        assert_eq!(*after.overlay_dismiss.lock().unwrap(), custom);
        *after.sidebar_open.lock().unwrap() = false;
        assert_eq!(*from_state(&after).overlay_dismiss, custom);
        let mut dismiss = serde_json::to_value(crate::ssot::build_snapshot(&after)).unwrap()["overlayDismiss"].clone();
        assert_eq!(dismiss.as_object_mut().unwrap().remove("pending"), Some(serde_json::json!([])));
        assert_eq!(dismiss, serde_json::to_value(custom).unwrap());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn corrupt_dismissal_blocks_use_defaults_and_keep_other_settings() {
        for block in [
            serde_json::json!({"timeoutSeconds": -1}),
            serde_json::json!({"timeoutSeconds": 7, "shortcut": {"key":27,"shift":false,"ctrl":false,"alt":false},"overlays":{}}),
            serde_json::json!({"timeoutSeconds": 10, "shortcut": {"key":16,"shift":false,"ctrl":false,"alt":false},"overlays":{}}),
        ] {
            let settings: Settings = serde_json::from_value(serde_json::json!({"sidebar_open":false,"boss_loot":{"autoSaveSeconds":20},"overlay_dismiss":block})).unwrap();
            let state = test_app_state();
            assert!(apply_to_state(&settings, &state).iter().any(|line| line.contains("dismiss")));
            assert_eq!(*state.overlay_dismiss.lock().unwrap(), crate::overlay_dismiss::DismissSettings::default());
            assert!(!from_state(&state).sidebar_open);
            assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 20);
        }
    }

    fn custom_read_hotkey() -> crate::read_hotkey::ReadHotkeySettings {
        crate::read_hotkey::ReadHotkeySettings {
            shortcut: crate::read_hotkey::Shortcut { key: 82, shift: false, ctrl: true, alt: false },
            delay_ms: 250,
            recalibrate_seconds: 20,
        }
    }
    #[test]
    fn read_hotkey_survives_a_restart_through_the_settings_file() {
        let dir = fresh_test_dir("read_hotkey_restart");
        let path = dir.join(SETTINGS_FILENAME);
        let before = test_app_state();
        *before.read_hotkey.lock().unwrap() = custom_read_hotkey();
        save_to(&path, &from_state(&before)).unwrap();
        let after = test_app_state();
        assert!(apply_to_state(&load_from(&path).unwrap(), &after).is_empty());
        assert_eq!(*after.read_hotkey.lock().unwrap(), custom_read_hotkey());
        let _ = fs::remove_dir_all(&dir);
    }
    #[test]
    fn read_hotkey_survives_an_unrelated_settings_write() {
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.read_hotkey = Salvaged::new(custom_read_hotkey());
        assert!(apply_to_state(&settings, &state).is_empty());
        *state.sidebar_open.lock().unwrap() = false;
        assert_eq!(*from_state(&state).read_hotkey, custom_read_hotkey());
    }
    #[test]
    fn read_hotkey_echoes_through_ssot() {
        let state = test_app_state();
        *state.read_hotkey.lock().unwrap() = custom_read_hotkey();
        let json = serde_json::to_value(crate::ssot::build_snapshot(&state)).unwrap();
        assert_eq!(
            json["readHotkey"],
            serde_json::json!({"shortcut": {"key": 82, "shift": false, "ctrl": true, "alt": false}, "delayMs": 250, "recalibrateSeconds": 20})
        );
    }
    #[test]
    fn read_hotkey_bad_delay_is_rejected_without_erasing_boss_loot_settings() {
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.boss_loot.auto_save_seconds = 30;
        settings.read_hotkey = Salvaged::new(crate::read_hotkey::ReadHotkeySettings {
            delay_ms: crate::read_hotkey::MAX_DELAY_MS + 1,
            ..custom_read_hotkey()
        });
        assert!(apply_to_state(&settings, &state).iter().any(|line| line.contains("read screen shortcut")));
        assert_eq!(*state.read_hotkey.lock().unwrap(), crate::read_hotkey::ReadHotkeySettings::default());
        assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 30);
    }
    #[test]
    fn read_hotkey_saved_on_a_boss_loot_key_is_rejected_and_the_boss_loot_key_kept() {
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.boss_loot.preview_shortcut = custom_read_hotkey().shortcut;
        settings.read_hotkey = Salvaged::new(custom_read_hotkey());
        assert!(apply_to_state(&settings, &state).iter().any(|line| line.contains("read screen shortcut")));
        assert_eq!(*state.read_hotkey.lock().unwrap(), crate::read_hotkey::ReadHotkeySettings::default());
        assert_eq!(from_state(&state).boss_loot.preview_shortcut, custom_read_hotkey().shortcut);
    }
    #[test]
    fn read_hotkey_bad_shortcut_is_rejected_without_erasing_boss_loot_settings() {
        let state = test_app_state();
        let mut settings = Settings::default();
        settings.boss_loot.auto_save_seconds = 30;
        let mut bad = custom_read_hotkey();
        bad.shortcut.key = 27;
        settings.read_hotkey = Salvaged::new(bad);
        assert!(apply_to_state(&settings, &state).iter().any(|line| line.contains("read screen shortcut")));
        assert_eq!(*state.read_hotkey.lock().unwrap(), crate::read_hotkey::ReadHotkeySettings::default());
        assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 30);
    }

    /// Loads `json` through the real file loader into a fresh state.
    fn apply_settings_file(name: &str, json: &str) -> (crate::AppState, Vec<String>) {
        let dir = fresh_test_dir(name);
        let path = dir.join(SETTINGS_FILENAME);
        fs::write(&path, json).unwrap();
        let loaded = load_from(&path).expect("a malformed read_hotkey block must not fail the file");
        let _ = fs::remove_dir_all(&dir);
        let state = test_app_state();
        let rejected = apply_to_state(&loaded, &state);
        (state, rejected)
    }
    #[test]
    fn read_hotkey_with_a_negative_delay_in_the_file_is_rejected_and_other_settings_kept() {
        let (state, rejected) = apply_settings_file(
            "read_hotkey_negative_delay",
            r#"{"sidebar_open":false,"boss_loot":{"autoSaveSeconds":30},
                "read_hotkey":{"shortcut":{"key":82,"shift":false,"ctrl":true,"alt":false},"delayMs":-1}}"#,
        );
        assert!(rejected.iter().any(|line| line.contains("read screen shortcut")), "{rejected:?}");
        assert_eq!(*state.read_hotkey.lock().unwrap(), crate::read_hotkey::ReadHotkeySettings::default());
        assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 30);
        assert!(!from_state(&state).sidebar_open);
    }
    #[test]
    fn read_hotkey_with_an_out_of_range_key_in_the_file_is_rejected_and_other_settings_kept() {
        let (state, rejected) = apply_settings_file(
            "read_hotkey_key_overflow",
            r#"{"sidebar_open":false,"boss_loot":{"autoSaveSeconds":30},
                "read_hotkey":{"shortcut":{"key":65536,"shift":false,"ctrl":true,"alt":false},"delayMs":0}}"#,
        );
        assert!(rejected.iter().any(|line| line.contains("read screen shortcut")), "{rejected:?}");
        assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 30);
        assert!(!from_state(&state).sidebar_open);
    }
    #[test]
    fn missing_read_hotkey_with_boss_loot_capture_on_its_default_falls_back_apart_from_it() {
        let (state, _) = apply_settings_file(
            "read_hotkey_default_on_capture",
            r#"{"boss_loot":{"captureShortcut":{"key":65,"shift":false,"ctrl":true,"alt":false}}}"#,
        );
        let ctrl = |key| crate::read_hotkey::Shortcut { key, shift: false, ctrl: true, alt: false };
        assert_eq!(from_state(&state).boss_loot.capture_shortcut, ctrl(65));
        assert_eq!(state.read_hotkey.lock().unwrap().shortcut, ctrl(81));
    }
    #[test]
    fn missing_read_hotkey_with_boss_loot_preview_on_its_default_falls_back_apart_from_it() {
        let (state, _) = apply_settings_file(
            "read_hotkey_default_on_preview",
            r#"{"boss_loot":{"previewShortcut":{"key":65,"shift":false,"ctrl":true,"alt":false}}}"#,
        );
        let ctrl = |key| crate::read_hotkey::Shortcut { key, shift: false, ctrl: true, alt: false };
        assert_eq!(from_state(&state).boss_loot.preview_shortcut, ctrl(65));
        assert_eq!(state.read_hotkey.lock().unwrap().shortcut, ctrl(81));
    }

    fn alt_shortcut(key: u16) -> crate::read_hotkey::Shortcut {
        crate::read_hotkey::Shortcut { key, shift: false, ctrl: false, alt: true }
    }
    fn custom_exchange_read() -> crate::exchange_read::ExchangeReadSettings {
        crate::exchange_read::ExchangeReadSettings { shortcut: alt_shortcut(5) }
    }

    mod keep_critical {
        use super::*;

        // keep:critical — irreversible: a saved Read exchange binding lost on
        // restart silently rebinds the player's chosen shortcut.
        #[test]
        fn the_read_exchange_binding_survives_a_restart_through_the_settings_file() {
            let dir = fresh_test_dir("exchange_read_restart");
            let path = dir.join(SETTINGS_FILENAME);
            let before = test_app_state();
            *before.exchange_read.lock().unwrap() = custom_exchange_read();
            save_to(&path, &from_state(&before)).unwrap();
            let after = test_app_state();
            let rejected = apply_to_state(&load_from(&path).unwrap(), &after);
            let _ = fs::remove_dir_all(&dir);
            assert_eq!(rejected, Vec::<String>::new());
            assert_eq!(*after.exchange_read.lock().unwrap(), custom_exchange_read());
        }

        // keep:critical — irreversible: any other command's save rebuilds the
        // whole file from the owners, so a binding not read back is erased.
        #[test]
        fn the_read_exchange_binding_survives_an_unrelated_settings_write() {
            let state = test_app_state();
            let mut settings = Settings::default();
            settings.exchange_read = Salvaged::new(custom_exchange_read());
            assert_eq!(apply_to_state(&settings, &state), Vec::<String>::new());
            *state.sidebar_open.lock().unwrap() = false;
            assert_eq!(*from_state(&state).exchange_read, custom_exchange_read());
        }

        // keep:critical — irreversible: a malformed block that fails the whole
        // file, or that is dropped without a report, loses every other setting
        // or hides why the binding changed.
        #[test]
        fn a_malformed_read_exchange_block_loads_the_default_and_keeps_the_other_settings() {
            for block in [r#"{"shortcut":{"key":"right","shift":false,"ctrl":false,"alt":true}}"#, "7", r#"{"shortcut":{"key":65536}}"#] {
                let json = format!(r#"{{"sidebar_open":false,"boss_loot":{{"autoSaveSeconds":30}},"exchange_read":{block}}}"#);
                let (state, rejected) = apply_settings_file("exchange_read_malformed", &json);
                assert!(rejected.iter().any(|line| line.contains("read exchange shortcut")), "{block}: {rejected:?}");
                assert_eq!(*state.exchange_read.lock().unwrap(), crate::exchange_read::ExchangeReadSettings::default(), "{block}");
                assert_eq!(from_state(&state).boss_loot.auto_save_seconds, 30, "{block}");
                assert!(!from_state(&state).sidebar_open, "{block}");
            }
        }

        // keep:critical — irreversible/silent: a stored binding that clashes with
        // the read key or a boss-loot key (or is a plain click) either panics at
        // start or makes one press start two reads; the read key keeps its own.
        #[test]
        fn a_clashing_or_refused_stored_read_exchange_binding_falls_back_to_the_first_free_candidate() {
            let ctrl_a = r#"{"shortcut":{"key":65,"shift":false,"ctrl":true,"alt":false},"delayMs":0}"#;
            let alt_right_read = r#"{"shortcut":{"key":2,"shift":false,"ctrl":false,"alt":true},"delayMs":0}"#;
            let cases = [
                (r#""read_hotkey":{alt_right_read}"#.replace("{alt_right_read}", alt_right_read), 2, 4),
                (format!(r#""read_hotkey":{ctrl_a},"exchange_read":{{"shortcut":{{"key":65,"shift":false,"ctrl":true,"alt":false}}}}"#), 65, 2),
                (r#""boss_loot":{"captureShortcut":{"key":4,"shift":false,"ctrl":false,"alt":true}},"exchange_read":{"shortcut":{"key":4,"shift":false,"ctrl":false,"alt":true}}"#.to_string(), 65, 2),
                (r#""exchange_read":{"shortcut":{"key":2,"shift":false,"ctrl":false,"alt":false}}"#.to_string(), 65, 2),
                (
                    format!(r#""read_hotkey":{alt_right_read},"boss_loot":{{"captureShortcut":{{"key":4,"shift":false,"ctrl":false,"alt":true}},"previewShortcut":{{"key":5,"shift":false,"ctrl":false,"alt":true}}}}"#),
                    2,
                    6,
                ),
            ];
            for (fields, read_key, exchange_key) in cases {
                let (state, rejected) = apply_settings_file("exchange_read_fallback", &format!("{{{fields}}}"));
                assert_eq!(state.read_hotkey.lock().unwrap().shortcut.key, read_key, "{fields}: {rejected:?}");
                assert_eq!(state.exchange_read.lock().unwrap().shortcut, alt_shortcut(exchange_key), "{fields}: {rejected:?}");
                assert!(rejected.iter().any(|line| line.contains("read exchange shortcut")), "{fields}: {rejected:?}");
            }
        }
    }

    /// The GPU-free flag has no `AppState` owner, so an unrelated save rebuilt
    /// from `from_state` must carry the stored choice forward, not reset it.
    #[test]
    fn webview_gpu_disabled_survives_an_unrelated_save() {
        let state = test_app_state();
        let mut existing = Settings::default();
        existing.webview_gpu_disabled = true;
        let mut target = from_state(&state);
        persist_overlay_settings(&existing, &mut target);
        let written = serde_json::to_string(&target).unwrap();
        let path = std::env::temp_dir().join("poe_test_webview_gpu_disabled_saved.json");
        fs::write(&path, written).unwrap();
        assert!(webview_gpu_disabled_in(&path));
        let _ = fs::remove_file(&path);
    }

    fn fresh_test_dir(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("poe_test_{}_{}", name, std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn dir_entries(dir: &Path) -> Vec<String> {
        let mut names: Vec<String> = fs::read_dir(dir)
            .unwrap()
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        names.sort();
        names
    }

    /// Without the write lock two writers read the same file and the later
    /// rename drops the earlier increment, or a reader sees no file mid-swap.
    #[test]
    fn concurrent_updates_lose_no_increment() {
        const THREADS: u32 = 8;
        const ITERATIONS: u32 = 50;
        let dir = fresh_test_dir("settings_concurrent_updates");
        let path = dir.join(SETTINGS_FILENAME);
        let mut start = Settings::default();
        start.lab.autoclear_minutes = 0;
        save_to(&path, &start).unwrap();
        let handles: Vec<_> = (0..THREADS)
            .map(|_| {
                let path = path.clone();
                std::thread::spawn(move || {
                    for _ in 0..ITERATIONS {
                        update_at(
                            &path,
                            |loaded| loaded.expect("settings file must stay readable and valid"),
                            |s| {
                                let mut next = s.clone();
                                next.lab.autoclear_minutes += 1;
                                next
                            },
                        )
                        .unwrap();
                    }
                })
            })
            .collect();
        for h in handles {
            h.join().unwrap();
        }
        let stored = load_from(&path).expect("final settings file parses");
        assert_eq!(stored.lab.autoclear_minutes, THREADS * ITERATIONS);
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn save_to_leaves_only_the_settings_file() {
        let dir = fresh_test_dir("settings_save_to_clean");
        let path = dir.join(SETTINGS_FILENAME);
        let mut s = Settings::default();
        s.lab.autoclear_minutes = 17;
        save_to(&path, &s).unwrap();
        assert_eq!(dir_entries(&dir), vec![SETTINGS_FILENAME.to_string()]);
        assert_eq!(load_from(&path).unwrap().lab.autoclear_minutes, 17);
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn temp_path_differs_per_call_and_is_never_the_fixed_name() {
        let path = Path::new("/x").join(SETTINGS_FILENAME);
        let first = temp_path_for(&path);
        let second = temp_path_for(&path);
        assert_ne!(first, second);
        for p in [&first, &second] {
            assert_ne!(p.file_name().unwrap(), "settings.json.tmp");
            assert_eq!(p.parent(), path.parent());
        }
    }

    /// A directory at the destination lets the temp write succeed and makes
    /// the rename fail on every platform.
    #[test]
    fn save_to_failed_rename_returns_err_and_removes_the_temp() {
        let dir = fresh_test_dir("settings_save_to_rename_fails");
        let path = dir.join(SETTINGS_FILENAME);
        fs::create_dir(&path).unwrap();
        let result = save_to(&path, &Settings::default());
        assert!(matches!(result, Err(SaveError::Rename(..))), "got {:?}", result);
        assert!(path.is_dir());
        assert_eq!(dir_entries(&dir), vec![SETTINGS_FILENAME.to_string()]);
        let _ = fs::remove_dir_all(&dir);
    }

    /// The startup read: only an explicit `true` turns the GPU off; a file
    /// from before the setting, a broken file and no file all leave it on.
    #[test]
    fn webview_gpu_disabled_in_reads_only_an_explicit_choice() {
        let dir = std::env::temp_dir().join("poe_test_webview_gpu_disabled_in");
        fs::create_dir_all(&dir).unwrap();
        let on = dir.join("on.json");
        fs::write(&on, r#"{"webview_gpu_disabled": true, "sidebar_open": false}"#).unwrap();
        let older = dir.join("older.json");
        fs::write(&older, r#"{"sidebar_open": false}"#).unwrap();
        let broken = dir.join("broken.json");
        fs::write(&broken, r#"{"webview_gpu_disabled": true"#).unwrap();
        assert!(webview_gpu_disabled_in(&on));
        assert!(!webview_gpu_disabled_in(&older));
        assert!(!webview_gpu_disabled_in(&broken));
        assert!(!webview_gpu_disabled_in(&dir.join("missing.json")));
        let _ = fs::remove_dir_all(&dir);
    }

    /// `proxy_url` has no `AppState` owner either, so an unrelated save must
    /// carry it forward for the next launch to read it.
    #[test]
    fn proxy_url_survives_an_unrelated_save() {
        let state = test_app_state();
        let mut existing = Settings::default();
        existing.proxy_url = "socks5://127.0.0.1:1080".into();
        let mut target = from_state(&state);
        persist_overlay_settings(&existing, &mut target);
        let path = std::env::temp_dir().join("poe_test_proxy_url_saved.json");
        fs::write(&path, serde_json::to_string(&target).unwrap()).unwrap();
        assert_eq!(proxy_config_at(Some(&path)).mode, via("socks5://127.0.0.1:1080"));
        let _ = fs::remove_file(&path);
    }

    #[test]
    fn proxy_trade_survives_an_unrelated_save() {
        let state = test_app_state();
        let mut existing = Settings::default();
        existing.proxy_trade = false;
        let mut target = from_state(&state);
        persist_overlay_settings(&existing, &mut target);
        let path = std::env::temp_dir().join("poe_test_proxy_trade_saved.json");
        fs::write(&path, serde_json::to_string(&target).unwrap()).unwrap();
        assert!(!proxy_config_at(Some(&path)).trade);
        let _ = fs::remove_file(&path);
    }

    #[test]
    fn privacy_accepted_revision_survives_persist_settings() {
        let (dir, path) = proxy_settings_file("privacy_carried", r#"{"privacy_accepted_revision":1}"#);
        let state = test_app_state();
        let result = update_at(&path, |loaded| loaded.unwrap(), |existing| {
            let mut target = from_state(&state);
            merge_stored_rows(existing, &mut target);
            target
        });
        let read_back = privacy_accepted_revision_at(Some(&path));
        let _ = fs::remove_dir_all(&dir);
        assert!(result.is_ok(), "{result:?}");
        assert_eq!(read_back, Some(1));
    }

    #[test]
    fn privacy_accepted_revision_reader_returns_none_for_a_file_that_is_not_json() {
        let (dir, path) = proxy_settings_file("privacy_not_json", r#"{"privacy_accepted_revision": 1"#);
        let read_back = privacy_accepted_revision_at(Some(&path));
        let _ = fs::remove_dir_all(&dir);
        assert_eq!(read_back, None);
    }

    /// A settings file holding `contents` in a fresh per-test directory.
    fn proxy_settings_file(name: &str, contents: &str) -> (PathBuf, PathBuf) {
        let dir = std::env::temp_dir().join(format!("poe_test_proxy_cfg_{name}"));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        let path = dir.join(SETTINGS_FILENAME);
        fs::write(&path, contents).unwrap();
        (dir, path)
    }

    fn proxy_mode_for(name: &str, contents: &str) -> crate::http::ProxyMode {
        let (dir, path) = proxy_settings_file(name, contents);
        let mode = proxy_config_at(Some(&path)).mode;
        let _ = fs::remove_dir_all(&dir);
        mode
    }

    fn via(raw: &str) -> crate::http::ProxyMode {
        crate::http::ProxyMode::Via(crate::http::ProxyUrl::parse(raw).unwrap().unwrap())
    }

    #[test]
    fn proxy_config_for_a_missing_settings_file_is_direct() {
        let dir = std::env::temp_dir().join("poe_test_proxy_cfg_missing");
        let _ = fs::remove_dir_all(&dir);
        assert_eq!(proxy_config_at(Some(&dir.join(SETTINGS_FILENAME))), crate::http::ProxyConfig::none());
    }

    #[test]
    fn proxy_config_without_a_settings_path_is_direct() {
        assert_eq!(proxy_config_at(None), crate::http::ProxyConfig::none());
    }

    #[test]
    fn proxy_config_for_a_settings_file_that_is_not_json_is_blocked() {
        assert_eq!(
            proxy_mode_for("not_json", r#"{"proxy_url": "http://p:1""#),
            crate::http::ProxyMode::Blocked("The settings file is not valid JSON, so the saved proxy is unknown. Nothing is sent until you fix or clear the proxy in Settings and restart the app.".to_string())
        );
    }

    /// A directory where the file should be: the read fails with an error
    /// other than NotFound.
    #[test]
    fn proxy_config_for_an_unreadable_settings_file_is_blocked() {
        let dir = std::env::temp_dir().join("poe_test_proxy_cfg_unreadable");
        let _ = fs::remove_dir_all(&dir);
        let path = dir.join(SETTINGS_FILENAME);
        fs::create_dir_all(&path).unwrap();
        let mode = proxy_config_at(Some(&path)).mode;
        let _ = fs::remove_dir_all(&dir);
        assert_eq!(
            mode,
            crate::http::ProxyMode::Blocked("The settings file could not be read, so the saved proxy is unknown. Nothing is sent until you fix or clear the proxy in Settings and restart the app.".to_string())
        );
    }

    #[test]
    fn proxy_config_for_a_saved_proxy_with_another_scheme_is_blocked() {
        assert_eq!(
            proxy_mode_for("other_scheme", r#"{"proxy_url":"ftp://p:21"}"#),
            crate::http::ProxyMode::Blocked("The saved proxy is unusable: Proxy must start with http://, https:// or socks5://. Nothing is sent until you fix or clear the proxy in Settings and restart the app.".to_string())
        );
    }

    #[test]
    fn proxy_config_for_a_saved_proxy_with_credentials_is_blocked() {
        assert_eq!(
            proxy_mode_for("credentials", r#"{"proxy_url":"http://user:pass@p:3128"}"#),
            crate::http::ProxyMode::Blocked("The saved proxy is unusable: Proxy credentials are not supported: the app window (WebView2) cannot use them. Use socks5://host:port or http://host:port. Nothing is sent until you fix or clear the proxy in Settings and restart the app.".to_string())
        );
    }

    #[test]
    fn proxy_config_for_a_proxy_url_that_is_not_text_is_blocked() {
        assert_eq!(
            proxy_mode_for("not_text", r#"{"proxy_url":5}"#),
            crate::http::ProxyMode::Blocked("The saved proxy is not text. Nothing is sent until you fix or clear the proxy in Settings and restart the app.".to_string())
        );
    }

    #[test]
    fn proxy_config_ignores_an_unrelated_bad_field() {
        assert_eq!(
            proxy_mode_for("unrelated_bad", r#"{"proxy_url":"http://p:3128","sidebar_open":"yes"}"#),
            via("http://p:3128")
        );
    }

    #[test]
    fn proxy_config_without_a_proxy_url_is_direct() {
        assert_eq!(proxy_mode_for("no_key", r#"{"sidebar_open":false}"#), crate::http::ProxyMode::Direct);
    }

    #[test]
    fn proxy_config_for_a_blank_proxy_url_is_direct() {
        assert_eq!(proxy_mode_for("blank", r#"{"proxy_url":"  "}"#), crate::http::ProxyMode::Direct);
    }

    #[test]
    fn proxy_config_for_a_valid_saved_proxy_routes_through_it() {
        assert_eq!(
            proxy_mode_for("valid", r#"{"proxy_url":"socks5://127.0.0.1:1080"}"#),
            via("socks5://127.0.0.1:1080")
        );
    }

    #[test]
    fn proxy_config_reads_trade_off() {
        let (dir, path) = proxy_settings_file("trade_off", r#"{"proxy_url":"http://p:3128","proxy_trade":false}"#);
        let trade = proxy_config_at(Some(&path)).trade;
        let _ = fs::remove_dir_all(&dir);
        assert!(!trade);
    }

    #[test]
    fn proxy_config_trade_defaults_on_when_absent() {
        let (dir, path) = proxy_settings_file("trade_absent", r#"{"proxy_url":"http://p:3128"}"#);
        let trade = proxy_config_at(Some(&path)).trade;
        let _ = fs::remove_dir_all(&dir);
        assert!(trade);
    }

    /// A save over a file whose proxy is unknown would reset it to defaults
    /// and unblock the next launch.
    #[test]
    fn an_update_leaves_a_settings_file_that_is_not_json_untouched() {
        let (dir, path) = proxy_settings_file("update_not_json", r#"{"proxy_url": "http://p:1""#);
        let result = update_at(&path, |loaded| loaded.unwrap_or_default(), |s| s.clone());
        let bytes = fs::read_to_string(&path).unwrap();
        let _ = fs::remove_dir_all(&dir);
        assert!(matches!(result, Err(SaveError::Unreadable(_))), "got {:?}", result);
        assert_eq!(bytes, r#"{"proxy_url": "http://p:1""#);
    }

    #[test]
    fn an_update_leaves_an_unreadable_settings_file_untouched() {
        let dir = std::env::temp_dir().join("poe_test_proxy_cfg_update_unreadable");
        let _ = fs::remove_dir_all(&dir);
        let path = dir.join(SETTINGS_FILENAME);
        fs::create_dir_all(&path).unwrap();
        let result = update_at(&path, |loaded| loaded.unwrap_or_default(), |s| s.clone());
        let still_dir = path.is_dir();
        let _ = fs::remove_dir_all(&dir);
        assert!(matches!(result, Err(SaveError::Unreadable(_))), "got {:?}", result);
        assert!(still_dir);
    }
    use super::*;
    use std::sync::atomic::{AtomicBool, AtomicU32};
    use std::sync::Mutex;

    /// A bare `AppState` for tests — the same literal
    /// `run()` builds, minus the runtime-only bits. Deliberately not a
    /// `Default` impl: `run()` stays the one production construction site, and
    /// a new field breaking this helper is the intended signal to decide
    /// whether it also needs a settings touch point.
    pub(crate) fn test_app_state() -> crate::AppState {
        crate::AppState {
            loot: crate::loot_capture::LootState::new(),
            read_hotkey: Mutex::new(crate::read_hotkey::ReadHotkeySettings::default()),
            exchange_read: Mutex::new(crate::exchange_read::ExchangeReadSettings::default()),
            overlay_dismiss: Mutex::new(crate::overlay_dismiss::DismissSettings::default()),
            dismiss_ledger: crate::overlay_dismiss::DismissLedger::default(),
            read_prompt: Mutex::new(crate::read_prompt::ReadPromptState::default()),
            device_id: String::new(),
            game_monitor: Mutex::new(None),
            pair_code: Mutex::new(String::new()),
            client_txt_path: Mutex::new(String::new()),
            server_url: Mutex::new(String::new()),
            lab_scan: crate::lab_scan::LabScanState::new(),
            lab_state: Mutex::new(crate::lab_state::LabState::Idle),
            logs: Mutex::new(Vec::new()),
            sidebar_open: Mutex::new(true),
            game_focused: Mutex::new(false),
            trade_client: crate::trade::TradeApiClient::new(&crate::http::ProxyConfig::none()),
            server_http: crate::http::client_builder(&crate::http::ProxyConfig::none(), crate::http::Transport::Other).build().unwrap(),
            proxy_in_effect: crate::http::ProxyConfig::none(),
            privacy_gate: crate::http::NoticeGate::default(),
            watcher_cancel: Mutex::new(None),
            comparator_data: Mutex::new(serde_json::json!({})),
            overlay_hook_stop: Mutex::new(None),
            focus_poller_stop: Mutex::new(None),
            debug_mode: Mutex::new(false),
            gem_band_dump: AtomicBool::new(false),
            trade_settings: Mutex::new(crate::settings::TradeSettings::default()),
            aspirant_trial_count: AtomicU32::new(0),
            in_lab: AtomicBool::new(false),
            game_in_foreground: AtomicBool::new(false),
            compass_settings: Mutex::new(crate::settings::CompassSettings::default()),
            lab_overlays_enabled: Mutex::new(true),
            lab_settings: Mutex::new(crate::settings::LabSettings::default()),
            ui_prefs: Mutex::new(std::collections::HashMap::new()),
            ssot: Mutex::new(crate::ssot::AppSsotSnapshot::default()),
            modules_enabled: Mutex::new(std::collections::HashMap::new()),
            module_handles: Mutex::new(std::collections::HashMap::new()),
            modules_shutting_down: AtomicBool::new(false),
            mercenary: Mutex::new(crate::mercenary::MercenarySlice::default()),
            merc: crate::mercenary::MercState::new(),
            temple: Mutex::new(crate::temple::slice::TempleSlice::default()),
            temple_state: crate::temple::TempleState::new(),
            exceptional_prices: Mutex::new(crate::font_alerts::PriceMirror::default()),
            screen: Mutex::new(None),
            widgets: Mutex::new(std::collections::BTreeMap::new()),
            ocr_regions: Mutex::new(Default::default()),
        }
    }

    #[test]
    fn manual_lab_mode_correction_keeps_completed_gems() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Normal".to_string();
        *state.lab_scan.detected_gems.lock().unwrap() = vec![
            "Fireball".to_string(),
            "Arc".to_string(),
            "Spark".to_string(),
        ];
        // A completed 3/3 scan leaves lab_state Idle; a generation bump does
        // not restart it, so clearing these names loses the comparison.
        crate::apply_manual_lab_mode(&state, "Dedication", |_| {});

        assert_eq!(
            *state.lab_scan.detected_gems.lock().unwrap(),
            ["Fireball", "Arc", "Spark"],
        );
    }

    #[test]
    fn manual_lab_mode_correction_notifies_without_clearing_selection() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        *state.lab_scan.detected_gems.lock().unwrap() = vec![
            "Fireball".to_string(),
            "Arc".to_string(),
            "Spark".to_string(),
        ];
        let mut events = Vec::new();

        crate::apply_manual_lab_mode(&state, "Normal", |event| events.push(event.to_string()));

        // The comparator reprices on lab-mode-changed, but gems-cleared
        // empties its selection even if Rust kept its detected names.
        assert_eq!(events, ["lab-mode-changed"]);
    }

    #[test]
    fn manual_lab_mode_correction_discards_partial_scan_gems() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Normal".to_string();
        crate::lab::commands::arm_gem_context(&state);
        *state.lab_scan.detected_gems.lock().unwrap() = vec!["Arc".to_string()];

        crate::apply_manual_lab_mode(&state, "Dedication", |_| {});

        assert!(state.lab_scan.detected_gems.lock().unwrap().is_empty());
    }

    #[test]
    fn lab_detection_area_switches_selected_mode() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        crate::record_lab_detection(&state, |detection| {
            detection.observe_area(75, "EndGame_Labyrinth_boss_1");
        });
        assert_eq!(state.lab_settings.lock().unwrap().lab_mode, "Normal");
    }

    #[test]
    fn lab_detection_font_switches_selected_mode() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Normal".to_string();
        crate::record_lab_detection(&state, |detection| {
            detection.observe_area(83, "EndGame_Labyrinth_boss_3");
        });
        crate::record_lab_detection(&state, |detection| {
            detection.observe_font(["corrupted_gem_reroll"], Some(2));
        });
        assert_eq!(state.lab_settings.lock().unwrap().lab_mode, "Dedication");
    }

    mod keep_regression {
        use super::*;

        /// 2026-11-29 22:25:30: a Dedication run's last-craft read with its
        /// corrupted options clipped switched the comparator to Normal.
        #[test]
        fn a_clipped_last_craft_read_keeps_the_dedication_mode() {
            let state = test_app_state();
            state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
            crate::record_lab_detection(&state, |detection| {
                detection.observe_area(83, "EndGame_Labyrinth_boss_3");
            });
            crate::record_lab_detection(&state, |detection| {
                detection.observe_font(["transform_random", "transform_direct"], None);
            });
            assert_eq!(state.lab_settings.lock().unwrap().lab_mode, "Dedication");
        }
    }

    #[test]
    fn lab_detection_mode_flip_invalidates_dictionary_generation() {
        use std::sync::atomic::Ordering;
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        state.lab_scan.gem_vocab_generation.store(7, Ordering::SeqCst);
        crate::record_lab_detection(&state, |detection| {
            detection.observe_area(75, "EndGame_Labyrinth_boss_1");
        });
        assert_eq!(state.lab_scan.gem_vocab_generation.load(Ordering::SeqCst), 8);
    }

    #[test]
    fn lab_detection_unchanged_mode_keeps_dictionary_generation() {
        use std::sync::atomic::Ordering;
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Normal".to_string();
        state.lab_scan.gem_vocab_generation.store(7, Ordering::SeqCst);
        crate::record_lab_detection(&state, |detection| {
            detection.observe_area(75, "EndGame_Labyrinth_boss_1");
        });
        assert_eq!(state.lab_scan.gem_vocab_generation.load(Ordering::SeqCst), 7);
    }

    #[test]
    fn lab_detection_manual_override_keeps_selected_mode() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        state.lab_scan.detection.lock().unwrap().override_mode();
        crate::record_lab_detection(&state, |detection| {
            detection.observe_area(75, "EndGame_Labyrinth_boss_1");
        });
        assert_eq!(state.lab_settings.lock().unwrap().lab_mode, "Dedication");
    }

    #[test]
    fn lab_detection_mode_flip_reports_auto_switch() {
        let state = test_app_state();
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        let update = crate::record_lab_detection(&state, |detection| {
            detection.observe_area(75, "EndGame_Labyrinth_boss_1");
        });
        assert_eq!(update.mode_change, Some(("Dedication".to_string(), "Normal")));
    }

    #[test]
    fn lab_detection_recording_does_not_wait_for_status_gem_lock() {
        use std::sync::{mpsc, Arc};
        use std::time::Duration;
        let state = Arc::new(test_app_state());
        state.lab_settings.lock().unwrap().lab_mode = "Dedication".to_string();
        let gems_guard = state.lab_scan.detected_gems.lock().unwrap();
        let (tx, rx) = mpsc::channel();
        let worker_state = Arc::clone(&state);
        let worker = std::thread::spawn(move || {
            let update = crate::record_lab_detection(&worker_state, |detection| {
                detection.observe_area(75, "EndGame_Labyrinth_boss_1");
            });
            tx.send(update.detected).unwrap();
        });
        let observed = rx.recv_timeout(Duration::from_secs(2));
        // Release before asserting: the mutated lock-order regression must
        // report a bounded failure instead of leaving a blocked test thread.
        drop(gems_guard);
        worker.join().unwrap();
        assert_eq!(observed, Ok(Some("Eternal")));
    }

    /// Fresh install: `apply_to_state` must fill the owner map with the registry
    /// defaults (effective from birth), and `from_state` must then write NOTHING
    /// — pinning an unchosen default in settings.json would freeze a user on it
    /// when a later version flips that default.
    #[test]
    fn a_module_left_at_its_default_is_not_written_to_settings() {
        let state = test_app_state();

        let _ = apply_to_state(&Settings::default(), &state);
        assert!(
            state
                .modules_enabled
                .lock()
                .unwrap()
                .contains_key("mercenary"),
            "precondition: the owner map is effective, so it carries every registry id",
        );

        let saved = from_state(&state);

        assert!(
            saved.modules.is_empty(),
            "an unchosen default must not reach settings.json, got {:?}",
            saved.modules,
        );
    }

    /// The five-touch-point cycle end to end: an explicit choice and a key this
    /// build does not recognise both survive `from_state` → `apply_to_state` →
    /// `from_state`. Guards the wiring, not just the pure helpers — dropping
    /// either touch point silently loses the user's choice on next launch.
    #[test]
    fn a_non_default_module_choice_round_trips_through_state() {
        let state = test_app_state();
        *state.modules_enabled.lock().unwrap() = [
            ("mercenary".to_string(), true),
            ("from_the_future".to_string(), true),
        ]
        .into_iter()
        .collect();

        let saved = from_state(&state);
        assert_eq!(
            saved.modules.get("mercenary"),
            Some(&true),
            "an explicit non-default choice must be persisted",
        );
        assert_eq!(
            saved.modules.get("from_the_future"),
            Some(&true),
            "a key from a newer build must be persisted verbatim",
        );

        // Next launch: a fresh state loads that file.
        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);
        assert_eq!(
            reloaded.modules_enabled.lock().unwrap().get("mercenary"),
            Some(&true),
            "the persisted choice must beat the registry default on load",
        );

        assert_eq!(
            from_state(&reloaded).modules,
            saved.modules,
            "the delta must be stable across a full cycle",
        );
    }

    /// The temple settings survive the cycle: one AppState Mutex out to two
    /// settings fields and back. Fails if `from_state` or `apply_to_state`
    /// drops either — which would silently reset the user's tuning on next
    /// launch.
    #[test]
    fn temple_settings_round_trip_through_state() {
        let state = test_app_state();
        let chosen = crate::temple::slice::TempleSettings {
            profile: crate::temple::slice::TempleProfileSettings {
                apex_score: 6.5,
                path_cost: 0.75,
                reroll_until_favourable: true,
                r4_keep_upgrade_targets: false,
            },
            config: crate::temple::strategy::TempleConfig {
                artefacts_of_the_vaal: false,
                scarab_of_timelines: true,
                consolidation: None,
            },
            // POE-257: the preset and its table ride the same cycle. Custom
            // with a real override, so a field dropped from `from_state` or
            // `apply_to_state` fails here rather than resetting the player's
            // table on the next launch.
            preset: crate::temple::preset::Preset::Custom,
            custom: crate::temple::preset::TempleCustomSettings {
                drops_weight: 0.0,
                rooms: std::collections::BTreeMap::from([(
                    "gem".to_string(),
                    vec![None, None, Some(250.0)],
                )]),
                ..Default::default()
            },
        };
        *state.temple_state.settings.lock().unwrap() = chosen.clone();

        let saved = from_state(&state);
        assert_eq!(saved.temple_config, chosen.config);

        // Next launch: a fresh state loads that file.
        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        assert_eq!(*reloaded.temple_state.settings.lock().unwrap(), chosen);
    }

    /// The slice's settings echo is seeded at load, not at loop start.
    ///
    /// The page and the overlay render the config flags and profile controls
    /// from `AppState.temple` alone (ADR-014: a page reads slices, not module
    /// state). With the module switched OFF no loop ever publishes, so without
    /// this seeding every control would sit at the derive default while
    /// `settings.json` said otherwise, with nothing to correct it. Fails if
    /// `apply_to_state` stops seeding, or seeds from the raw file rather than
    /// from the validated owner.
    #[test]
    fn loading_settings_seeds_the_slice_echo_the_page_renders_its_controls_from() {
        let settings = Settings {
            temple_config: crate::temple::strategy::TempleConfig {
                artefacts_of_the_vaal: false,
                scarab_of_timelines: true,
                consolidation: None,
            },
            temple_profile: crate::temple::slice::TempleProfileSettings {
                apex_score: 6.5,
                path_cost: 0.75,
                reroll_until_favourable: true,
                r4_keep_upgrade_targets: false,
            },
            ..Settings::default()
        };
        let state = test_app_state();

        let _ = apply_to_state(&settings, &state);

        let slice = state.temple.lock().unwrap().clone();
        assert_eq!(slice.config, settings.temple_config);
        assert_eq!(slice.profile, settings.temple_profile);
        // POE-415: the Consolidation row's tooltip glosses ride the same
        // seeding, so the page can explain the options with the module off.
        assert_eq!(
            serde_json::to_value(&slice).expect("slice serialises")["consolidationGlosses"],
            serde_json::json!({
                "nonResidentExtraTier": "T1 room: upgrade → T3, change → T1",
                "residentCarry": "T1 room: upgrade → T2, change → T2",
                "notTaken": "T1 room: upgrade → T2, change → T1",
                "cradle": "always built at tier 3",
                "unsetPlays": "nonResidentExtraTier"
            }),
        );
    }

    /// A frame measurement fixed at a known instant, so a round trip has real
    /// numbers to lose. 1920x1200 at 1.0 is the reference fixture's own screen
    /// (see `ssot::ScreenSlice`'s unit note).
    fn measured_screen(source: crate::ssot::ScreenScaleSource) -> crate::ssot::ScreenSlice {
        crate::ssot::ScreenSlice {
            width: 1920,
            height: 1080,
            ui_scale: 0.9,
            source,
            // A real display, so a round trip that dropped the identity is
            // visible as a `0` rather than as the same `0` it started with.
            monitor_id: 65_537,
            origin: (-1920, 0),
            // As the writers build one — never a literal, so the round-trip
            // tests below run against the flag the app actually publishes.
            verified_this_session: crate::ssot::verifies_the_screen(source),
            measured_at_ms: 1_724_000_000_000,
            client: [0, 0, 1920, 1080],
            anchors: None,
        }
    }

    /// The five-touch-point cycle for the screen scale: a frame measurement
    /// reaches settings.json through `from_state` and comes back through
    /// `apply_to_state` LABELLED as remembered, with every number intact.
    /// Fails if either touch point is dropped — the next session would then
    /// have no idea what this screen's UI scale is until a recruit window
    /// happened to open, which is the whole point of persisting it.
    #[test]
    fn a_frame_measured_screen_scale_round_trips_through_state_as_remembered() {
        let state = test_app_state();
        let anchors = Some(crate::ssot::Anchors {
            temple_entrance: Some([111, 222]),
            merc_panel: Some([120, 220]),
        });
        *state.screen.lock().unwrap() =
            Some(crate::ssot::ScreenSlice {
                anchors,
                ..measured_screen(crate::ssot::ScreenScaleSource::MercFrame)
            });

        let saved = from_state(&state);
        let stored = saved
            .screen_scale
            .expect("a frame measurement must reach settings.json");
        assert_eq!((stored.width, stored.height), (1920, 1080));
        assert_eq!(stored.ui_scale, 0.9);
        assert_eq!(stored.measured_at_ms, 1_724_000_000_000);
        assert_eq!(stored.client, [0, 0, 1920, 1080]);
        assert_eq!(stored.anchors, anchors);

        // Next launch: a fresh state loads that file.
        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        let loaded = reloaded
            .screen
            .lock()
            .unwrap()
            .expect("the load must fill the slice");
        assert_eq!((loaded.width, loaded.height), (1920, 1080));
        assert_eq!(loaded.ui_scale, 0.9);
        assert_eq!(
            loaded.measured_at_ms, 1_724_000_000_000,
            "the age must survive with the number it belongs to",
        );
        assert_eq!(
            loaded.source,
            crate::ssot::ScreenScaleSource::Remembered,
            "a loaded scale was not measured this run and must say so",
        );
        assert_eq!(loaded.client, [0, 0, 1920, 1080]);
        assert_eq!(loaded.anchors, anchors);
    }

    /// POE-237's half of the same cycle: WHICH display the number was measured
    /// on has to survive the restart, or the lazy prune has nothing to compare
    /// against and a player with two 1920x1080 monitors loads a scale measured
    /// on the other one with no way for anything to notice. Fails if
    /// `from_slice` or `to_slice` drops either field, or if the struct never
    /// grew them.
    #[test]
    fn the_display_a_scale_was_measured_on_round_trips_through_settings() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::MercFrame));

        let saved = from_state(&state);
        let stored = saved.screen_scale.expect("a frame measurement must reach settings.json");
        assert_eq!(stored.monitor_id, 65_537);
        assert_eq!(stored.origin, (-1920, 0));

        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        let loaded = reloaded.screen.lock().unwrap().expect("the load must fill the slice");
        assert_eq!(
            loaded.monitor_id, 65_537,
            "the handle is carried through a restart for the log and the Settings card",
        );
        assert_eq!(loaded.origin, (-1920, 0));
    }

    /// Every settings.json written before POE-237 stored a scale with no
    /// display. It must load as UNKNOWN — handle `0`, origin `(0, 0)`, which
    /// `ssot::different_display` reads as the primary display — rather than
    /// failing the file, which would lose every remembered scale on upgrade.
    #[test]
    fn a_screen_scale_written_before_the_display_was_recorded_loads_as_unknown() {
        let parsed: Settings = serde_json::from_str(
            r#"{"screen_scale":{"width":1920,"height":1080,"ui_scale":0.9,"measured_at_ms":1724000000000}}"#,
        )
        .expect("a stored scale without the display must still parse");

        let stored = parsed.screen_scale.expect("the scale itself must load");
        assert_eq!((stored.width, stored.height), (1920, 1080), "the measurement is untouched");
        assert_eq!(stored.monitor_id, 0, "0 is the unknown handle");
        assert_eq!(stored.origin, (0, 0));
    }

    /// The one number a restart must NOT carry (POE-240). A frame measurement
    /// that verified the screen last session says nothing about the screen this
    /// one is drawn on — the monitor may have changed, or the game's UI scale —
    /// so the load comes back unverified and the Settings card says "trusted
    /// from last session" until a gold frame confirms it again. Fails if
    /// `ScreenScaleSetting` grows the field, or if `to_slice` hard-codes `true`.
    #[test]
    fn a_verified_screen_scale_comes_back_unverified_after_a_restart() {
        let state = test_app_state();
        let verified = measured_screen(crate::ssot::ScreenScaleSource::MercFrame);
        assert!(
            verified.verified_this_session,
            "the frame measurement this test saves must be a verified one",
        );
        *state.screen.lock().unwrap() = Some(verified);

        let saved = from_state(&state);
        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        let loaded = reloaded
            .screen
            .lock()
            .unwrap()
            .expect("the load must fill the slice");
        assert!(
            !loaded.verified_this_session,
            "a restart has looked at nothing and must not claim it verified the screen",
        );
    }

    /// The OCR-derived scale is never written. It sits 6-12 px off the frame
    /// (POE-214's diagnosis), and next session would read it back under the
    /// same `remembered` label a real measurement gets, with nothing to tell
    /// the two apart.
    #[test]
    fn an_ocr_measured_screen_scale_is_not_persisted() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::MercOcr));

        assert_eq!(
            from_state(&state).screen_scale,
            None,
            "the drifting cue must not reach settings.json",
        );
    }

    /// The Recalibrate press has to outlive the session it was made in. A
    /// machine running neither module has no other way to reach the file at
    /// all, so refusing this would mean the button bought one session and the
    /// hard 1080p assumption came back on the next launch (POE-278).
    #[test]
    fn a_capture_derived_screen_scale_is_persisted() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::Capture));

        let stored = from_state(&state)
            .screen_scale
            .expect("a Recalibrate press must survive a restart");

        assert_eq!((stored.width, stored.height), (1920, 1080));
        assert_eq!(stored.ui_scale, 0.9);
    }

    /// A session that loaded a scale and never measured one writes back what
    /// it loaded. Without this the first save from any command nulls the field
    /// (the whole file is rewritten from `from_state`) and the remembered
    /// value is gone for good — the worst case being a user whose merc module
    /// is off.
    #[test]
    fn a_remembered_screen_scale_is_written_back_unchanged() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::Remembered));

        let stored = from_state(&state)
            .screen_scale
            .expect("a loaded scale must survive a session that never measured");

        assert_eq!((stored.width, stored.height), (1920, 1080));
        assert_eq!(stored.ui_scale, 0.9);
        assert_eq!(stored.measured_at_ms, 1_724_000_000_000);
    }

    /// The full cycle the `Capture` doc claims: stored by `from_slice`, read
    /// back by `apply_to_state` under the `Remembered` label — never as
    /// `Capture`, because a load is not a measurement whatever produced the
    /// numbers. Without the round trip, a change that special-cased `Capture`
    /// on the load side would pass every other test in this file.
    #[test]
    fn a_capture_derived_screen_scale_reloads_as_remembered() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::Capture));
        let saved = from_state(&state);

        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        let slice = reloaded
            .screen
            .lock()
            .unwrap()
            .expect("the stored press comes back at startup");
        assert_eq!(slice.source, crate::ssot::ScreenScaleSource::Remembered);
        assert_eq!(slice.ui_scale, 0.9);
        assert!(
            !slice.verified_this_session,
            "a load is not a verification, whatever measured the numbers",
        );
    }

    /// A save triggered by some OTHER command must not lose the remembered
    /// scale — the `test_overlay_settings_survive_persist_cycle` hazard, one
    /// door along: `persist_settings` rewrites the whole file from
    /// `from_state`, and `Settings` has no `skip_serializing_if`, so a field
    /// that function does not read is nulled by the next unrelated save.
    #[test]
    fn a_save_from_another_command_keeps_the_remembered_screen_scale() {
        let state = test_app_state();
        let loaded = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1200,
                ui_scale: 1.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1200],
                anchors: None,
            }),
            ..Settings::default()
        };
        let _ = apply_to_state(&loaded, &state);

        // Another command changes an unrelated preference and persists.
        *state.sidebar_open.lock().unwrap() = false;
        let saved = from_state(&state);

        assert!(!saved.sidebar_open, "precondition: the unrelated change is what is being saved");
        assert_eq!(
            saved.screen_scale, loaded.screen_scale,
            "the remembered scale must survive an unrelated save",
        );
    }

    /// The on-disk key and its inner keys. The file is hand-editable and
    /// forward-compatible by convention; renaming either half silently drops
    /// every user's remembered scale on the next launch.
    #[test]
    fn the_remembered_scale_is_stored_under_snake_case_keys() {
        let settings = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1080,
                ui_scale: 0.9,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1080],
                anchors: None,
            }),
            ..Settings::default()
        };

        let json = serde_json::to_value(&settings).expect("settings must serialize");

        assert_eq!(json["screen_scale"]["width"], 1920);
        assert_eq!(json["screen_scale"]["height"], 1080);
        assert_eq!(json["screen_scale"]["measured_at_ms"], 1_724_000_000_000u64);
        assert_eq!(
            json["screen_scale"]["ui_scale"].as_f64().expect("ui_scale must be a number") as f32,
            0.9_f32,
        );
    }

    /// The measured scale is an `f32` that goes to disk through `f64` JSON and
    /// comes back. It has to return BIT-EQUAL: a consumer multiplies a rect by
    /// it, and this test is what says a widened or truncated field would be
    /// caught rather than showing up as a few px of drift next session.
    /// 0.8985 is a real fit value, not a round one.
    #[test]
    fn a_screen_scale_survives_the_json_text_round_trip_exactly() {
        let settings = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 2560,
                height: 1440,
                ui_scale: 0.8985_f32,
                measured_at_ms: 1_724_000_000_123,
                // A windowed client is smaller and offset inside the captured
                // monitor; both it and the remembered module origins must stay
                // intact through the JSON text path.
                monitor_id: 0,
                origin: (0, 0),
                client: [120, 40, 1600, 900],
                anchors: Some(crate::ssot::Anchors {
                    temple_entrance: Some([920, 753]),
                    merc_panel: Some([748, 594]),
                }),
            }),
            ..Settings::default()
        };

        let text = serde_json::to_string(&settings).expect("settings must serialize");
        let parsed: Settings = serde_json::from_str(&text).expect("its own output must parse");

        let stored = parsed.screen_scale.expect("the scale must survive the file");
        assert_eq!((stored.width, stored.height), (2560, 1440));
        assert_eq!(stored.ui_scale, 0.8985_f32, "the fit must come back bit-equal");
        assert_eq!(stored.measured_at_ms, 1_724_000_000_123);
        assert_eq!(stored.client, [120, 40, 1600, 900]);
        assert_eq!(
            stored.anchors,
            Some(crate::ssot::Anchors {
                temple_entrance: Some([920, 753]),
                merc_panel: Some([748, 594]),
            }),
        );
    }

    /// The shape a save from an OCR-only session used to write, and the one a
    /// hand-edit writes to forget a screen: an explicit `null` is a present key
    /// with no value, which the container-level `#[serde(default)]` does not
    /// cover. It must load as unmeasured rather than fail the whole file.
    #[test]
    fn an_explicit_null_screen_scale_loads_as_unmeasured() {
        let parsed: Settings =
            serde_json::from_str(r#"{"server_url":"https://kept.example","screen_scale":null}"#)
                .expect("an explicit null must still parse");

        assert_eq!(parsed.server_url, "https://kept.example");
        assert_eq!(parsed.screen_scale, None);
    }

    /// A settings.json written BEFORE POE-234 WI-2 carries `temple_calibration`,
    /// the temple's own private screen scale, which that work item deleted in
    /// favour of the one shared `screen_scale`.
    ///
    /// It must LOAD, and the rest of the file must survive it. Serde ignores an
    /// unknown key only because nothing here asks for `deny_unknown_fields`, and
    /// adding that attribute would turn every affected user's next launch into a
    /// reset of every unrelated preference in the file.
    #[test]
    fn a_settings_file_with_the_retired_temple_calibration_still_loads() {
        let parsed: Settings = serde_json::from_str(
            r#"{"server_url":"https://kept.example",
                "temple_calibration":{"screen_w":2560,"screen_h":1440,"scale":1.13}}"#,
        )
        .expect("a pre-POE-234 file must still parse");

        assert_eq!(
            parsed.server_url.as_str(),
            "https://kept.example",
            "the rest of the file survives the retired key",
        );
    }

    /// …and the key is GONE from the next save rather than carried through.
    ///
    /// The opposite of the rule `widgets` follows for a retired widget id, and
    /// the contrast is the point: a dead placement is the user's own arrangement
    /// and is worth keeping, while a dead calibration is a second answer to a
    /// question this app now has one answer to (ADR-020), and leaving it in the
    /// file is how a downgrade quietly re-arms it.
    #[test]
    fn the_retired_temple_calibration_is_not_written_back_on_the_next_save() {
        let parsed: Settings = serde_json::from_str(
            r#"{"server_url":"https://kept.example",
                "temple_calibration":{"screen_w":2560,"screen_h":1440,"scale":1.13}}"#,
        )
        .expect("a pre-POE-234 file must still parse");

        let json: serde_json::Value =
            serde_json::from_str(&serde_json::to_string(&parsed).expect("settings must serialize"))
                .expect("its own output must parse");

        assert!(
            json.get("temple_calibration").is_none(),
            "the retired key must not be written back, got {json}",
        );
    }

    /// The same rule for POE-253's own retired key. Every settings.json written
    /// before it carries `temple_keys`, and the setting behind it is gone: the
    /// stones drop from the kill inside the incursion, after the sheet has been
    /// read, so the count was a prediction nobody could fill in.
    ///
    /// The file must LOAD, the rest of it must survive, and the dead key must
    /// not come back on the next save. Serde ignores it only because nothing
    /// asks for `deny_unknown_fields` — adding that attribute would turn every
    /// affected user's next launch into a reset of every unrelated preference.
    #[test]
    fn a_settings_file_that_still_carries_temple_keys_loads_and_ignores_it() {
        let parsed: Settings = serde_json::from_str(
            r#"{"server_url":"https://kept.example","temple_keys":2}"#,
        )
        .expect("a pre-POE-253 file must still parse");

        assert_eq!(
            parsed.server_url.as_str(),
            "https://kept.example",
            "the rest of the file survives the retired key",
        );

        let json: serde_json::Value =
            serde_json::from_str(&serde_json::to_string(&parsed).expect("settings must serialize"))
                .expect("its own output must parse");
        assert!(
            json.get("temple_keys").is_none(),
            "the retired key must not be written back, got {json}",
        );
    }

    /// The Custom table survives a switch to Default and back (POE-257 AC).
    ///
    /// The whole reason `temple_preset` and `temple_custom` are two fields:
    /// the table has to outlive periods of not being in force, or a player who
    /// looks at Default once loses the numbers they typed. This walks the real
    /// cycle — state, save, load, state — with the preset flipped in between
    /// and flipped back. Fails if either half is folded into an "active preset"
    /// blob, or if `from_state` stops reading the table while Default is on.
    #[test]
    fn the_custom_table_survives_a_switch_to_default_and_back() {
        let state = test_app_state();
        let mine = crate::temple::preset::TempleCustomSettings {
            drops_weight: 0.0,
            c_per_rarity: 2.5,
            rooms: std::collections::BTreeMap::from([(
                "corruption".to_string(),
                vec![None, None, Some(1234.0)],
            )]),
            ..Default::default()
        };
        *state.temple_state.settings.lock().unwrap() = crate::temple::slice::TempleSettings {
            preset: crate::temple::preset::Preset::Custom,
            custom: mine.clone(),
            ..Default::default()
        };

        // Switch to Default, and round-trip through the file as a restart
        // would.
        state.temple_state.settings.lock().unwrap().preset = crate::temple::preset::Preset::Default;
        let on_disk = from_state(&state);
        let reloaded: Settings =
            serde_json::from_str(&serde_json::to_string(&on_disk).expect("settings serialise"))
                .expect("its own output parses");
        let restarted = test_app_state();
        let _ = apply_to_state(&reloaded, &restarted);

        assert_eq!(
            restarted.temple_state.settings.lock().unwrap().preset,
            crate::temple::preset::Preset::Default,
            "the switch itself persisted",
        );
        assert_eq!(
            restarted.temple_state.settings.lock().unwrap().custom,
            mine,
            "and the table the player is not currently using survived it",
        );

        // Switch back: the same numbers are in force again, unedited.
        restarted.temple_state.settings.lock().unwrap().preset =
            crate::temple::preset::Preset::Custom;
        let settings = restarted.temple_state.settings.lock().unwrap().clone();
        assert_eq!(settings.custom, mine);
        assert_eq!(
            crate::temple::slice::value_read(
                &settings,
                &crate::temple::market::MarketInput::none(),
            )
            .get("corruption", crate::temple::strategy::Tier::T3)
            .expect("the corruption line is valued")
            .total,
            1234.0,
            "and switching back puts them back in force",
        );
    }

    /// One malformed entry in a hand-edited Custom table costs its own room,
    /// says so, and lets the other 24 load (POE-257 D4).
    ///
    /// The opposite of the rule beside it: `temple_profile` is rejected whole,
    /// because a scorer on half a profile is worse than one on the default.
    /// A table of 25 independent numbers is not that, and rejecting it whole
    /// would throw away everything the player meant over one bad character.
    /// Fails if `apply_to_state` reverts to the all-or-nothing rule, or if it
    /// swallows the refusal instead of reporting it.
    #[test]
    fn one_malformed_custom_entry_is_refused_by_name_and_the_rest_of_the_table_loads() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"rooms":{"corruption":[null,null,-5],
                                          "gem":[null,null,777]}}}"#,
        )
        .expect("a hand-edited file must still parse");

        let state = test_app_state();
        let rejected = apply_to_state(&parsed, &state);

        assert_eq!(
            rejected.len(),
            1,
            "one refusal, and nothing else rejected: {rejected:?}",
        );
        assert!(
            rejected[0].contains("corruption") && rejected[0].contains("tier 3"),
            "the refusal names the offending key and tier: {rejected:?}",
        );
        let settings = state.temple_state.settings.lock().unwrap().clone();
        assert_eq!(
            settings.preset,
            crate::temple::preset::Preset::Custom,
            "the preset loaded",
        );
        let valued = crate::temple::slice::value_read(
            &settings,
            &crate::temple::market::MarketInput::none(),
        );
        assert_eq!(
            valued
                .get("gem", crate::temple::strategy::Tier::T3)
                .expect("valued")
                .total,
            777.0,
            "the survivor is in force",
        );
        assert_ne!(
            valued
                .get("corruption", crate::temple::strategy::Tier::T3)
                .expect("valued")
                .total,
            -5.0,
            "and the refused room is back on the formula, not at its bad value",
        );
    }

    /// The table the load STORES is the salvaged one, so one bad entry in a
    /// hand-edited file does not write-lock the editor (POE-259).
    ///
    /// The echo the editor reads is this stored table, and the editor writes a
    /// WHOLE table back. Store the file's own and the bad entry rides in the
    /// echo, straight into `TempleCustomSettings::validate` — which is
    /// `temple_set_custom`'s only gate — and every later edit is refused over
    /// a room the player is not touching and cannot see. Fails if the raw
    /// table is stored again: the unrelated edit below stops being accepted.
    ///
    /// The surviving entry is asserted alongside, because the cheap way to
    /// pass the first half is to store nothing at all.
    #[test]
    fn a_bad_entry_is_dropped_from_the_stored_table_so_the_next_edit_is_still_accepted() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"rooms":{"corruption":[null,null,-5],
                                          "gem":[null,null,777]}}}"#,
        )
        .expect("a hand-edited file must still parse");

        let state = test_app_state();
        let _ = apply_to_state(&parsed, &state);
        let stored = state.temple_state.settings.lock().unwrap().custom.clone();

        assert!(
            !stored.rooms.contains_key("corruption"),
            "the entry the load refused is not in the echo: {:?}",
            stored.rooms,
        );
        assert_eq!(
            stored.rooms.get("gem").map(Vec::as_slice),
            Some([None, None, Some(777.0)].as_slice()),
            "and the entry it accepted is, unchanged",
        );

        // What the editor does next: the echo it just read, with one unrelated
        // cell changed, handed back whole.
        let mut edited = stored.clone();
        edited
            .rooms
            .insert("gem".to_string(), vec![Some(12.0), None, Some(777.0)]);

        assert_eq!(
            edited.validate(),
            Ok(()),
            "an edit to another room is not refused over the bad entry",
        );
    }

    /// A rate this build cannot apply is reset to the shipped one, said out
    /// loud, and does not write-lock the editor either (POE-259).
    ///
    /// The knob half of the same failure as the test above. A hand-edited
    /// `"tierFraction": 2.5` is well-typed, so `Salvaged` never sees it and it
    /// reaches the echo as a number — where it would be handed back to
    /// `TempleCustomSettings::validate` on the player's next cell edit and
    /// refuse a write about a room entirely. Both bad rates are stated, so the
    /// load cannot pass by stopping at the first.
    ///
    /// Reset and not merely reported: `valuation::tier_fraction` would clamp
    /// 2.5 to 1.0 and `valuation::rate` would floor -1 to 0, so leaving the
    /// file's numbers in the echo shows the player two rates the app does not
    /// apply.
    #[test]
    fn a_rate_this_build_cannot_apply_is_reset_to_the_shipped_one_and_named() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"tierFraction":2.5,"dropsWeight":-1}}"#,
        )
        .expect("a hand-edited file must still parse");

        let state = test_app_state();
        let rejected = apply_to_state(&parsed, &state);
        let stored = state.temple_state.settings.lock().unwrap().custom.clone();

        assert_eq!(stored.tier_fraction, 0.8, "the shipped fraction is in force");
        assert_eq!(stored.drops_weight, 1.0, "and the shipped drops weight");
        assert_eq!(rejected.len(), 2, "one line per reset rate: {rejected:?}");
        assert!(
            rejected
                .iter()
                .any(|line| line.contains("tier fraction")
                    && line.contains("2.5")
                    && line.contains("0.8")),
            "the fraction's line names the knob, the file's number and the default: {rejected:?}",
        );
        assert!(
            rejected
                .iter()
                .any(|line| line.contains("drops weight")
                    && line.contains("-1")
                    && line.contains("1")),
            "and so does the drops weight's: {rejected:?}",
        );

        // What the editor does next: the echo it just read, with one unrelated
        // cell changed, handed back whole.
        let mut edited = stored.clone();
        edited
            .rooms
            .insert("gem".to_string(), vec![None, None, Some(777.0)]);

        assert_eq!(
            edited.validate(),
            Ok(()),
            "an edit to a room is not refused over the rate that was reset",
        );
    }

    /// A wrong-typed `temple_custom` costs the player their Custom table and
    /// nothing else.
    ///
    /// `Settings` deserialises as a unit, so without the tolerant reader one
    /// bad value inside this block aborts the WHOLE file and `load` falls back
    /// to `Settings::default()` — silently resetting the server URL, the
    /// capture regions, the overlay layout and every other preference. That is
    /// the failure `modules_or_default` was written for, and this block is the
    /// second schema-shaped area a hand edit can reach. Fails if
    /// `deserialize_with` is dropped: the whole parse errors instead.
    #[test]
    fn a_wrong_typed_temple_custom_drops_only_that_block() {
        let parsed: Settings = serde_json::from_str(
            r#"{"server_url":"https://example.test",
                "temple_preset":"custom",
                "temple_custom":{"rooms":{"gem":"quite a lot"}}}"#,
        )
        .expect("the rest of the file must still parse");

        assert_eq!(parsed.server_url, "https://example.test", "unrelated survives");
        assert_eq!(
            *parsed.temple_preset,
            crate::temple::preset::Preset::Custom,
            "so does the neighbouring temple field",
        );
        assert_eq!(
            *parsed.temple_custom,
            crate::temple::preset::TempleCustomSettings::default(),
            "and only the malformed block is back on its defaults",
        );
        assert!(
            parsed.temple_custom.was_salvaged(),
            "and the file remembers that it was replaced, not merely absent",
        );
        assert!(!parsed.temple_preset.was_salvaged());
    }

    /// POE-366: 3.30 removed vials, and the vial knob went with them. Every
    /// settings.json written since POE-262 carries `temple_custom.vialsPerRun`;
    /// it must load with no salvage warning, and the knobs beside it survive.
    #[test]
    fn a_settings_file_with_the_retired_vials_per_run_still_loads() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"vialsPerRun":0.3,"cPerRarity":0.75}}"#,
        )
        .expect("a file with vialsPerRun must still parse");
        assert!(!parsed.temple_custom.was_salvaged());

        let state = test_app_state();
        let rejected = apply_to_state(&parsed, &state);

        assert_eq!(rejected, Vec::<String>::new(), "nothing to report");
        assert_eq!(
            state.temple_state.settings.lock().unwrap().custom.c_per_rarity,
            0.75,
            "the neighbouring knob survives",
        );
    }

    /// …and the retired key is gone from the next save.
    #[test]
    fn the_retired_vials_per_run_is_not_written_back_on_the_next_save() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"vialsPerRun":0.3,"cPerRarity":0.75}}"#,
        )
        .expect("a file with vialsPerRun must still parse");

        let json: serde_json::Value =
            serde_json::from_str(&serde_json::to_string(&parsed).expect("settings must serialize"))
                .expect("its own output must parse");

        assert!(
            json["temple_custom"].get("vialsPerRun").is_none(),
            "the retired key must not be written back, got {json}",
        );
        assert_eq!(json["temple_custom"]["cPerRarity"], 0.75);
    }

    /// POE-369: 3.30 removed item quantity, and the quantity knob went with
    /// it. Settings written before carry `temple_custom.cPerQuantity`; it must
    /// load with no salvage warning, and the knobs beside it survive.
    #[test]
    fn a_settings_file_with_the_retired_c_per_quantity_still_loads() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"cPerQuantity":0.3,"cPerRarity":0.75}}"#,
        )
        .expect("a file with cPerQuantity must still parse");
        assert!(!parsed.temple_custom.was_salvaged());

        let state = test_app_state();
        let rejected = apply_to_state(&parsed, &state);

        assert_eq!(rejected, Vec::<String>::new(), "nothing to report");
        assert_eq!(
            state.temple_state.settings.lock().unwrap().custom.c_per_rarity,
            0.75,
            "the neighbouring knob survives",
        );
    }

    /// POE-370: the shipped rarity rate moved to 1 c per %, and a Custom table
    /// saved at the old 0.25 c keeps its own number — there is no migration.
    /// Fails if the loader re-seeds Custom from `Knobs::default`.
    #[test]
    fn a_stored_custom_rarity_rate_is_kept_when_the_default_moves() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom","temple_custom":{"cPerRarity":0.25}}"#,
        )
        .expect("a stored Custom table must parse");

        let state = test_app_state();
        let rejected = apply_to_state(&parsed, &state);

        assert_eq!(rejected, Vec::<String>::new(), "nothing to report");
        assert_eq!(
            state.temple_state.settings.lock().unwrap().custom.c_per_rarity,
            0.25,
            "the stored rate, not the 1 c default",
        );
    }

    /// …and the retired key is gone from the next save.
    #[test]
    fn the_retired_c_per_quantity_is_not_written_back_on_the_next_save() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"custom",
                "temple_custom":{"cPerQuantity":0.3,"cPerRarity":0.75}}"#,
        )
        .expect("a file with cPerQuantity must still parse");

        let json: serde_json::Value =
            serde_json::from_str(&serde_json::to_string(&parsed).expect("settings must serialize"))
                .expect("its own output must parse");

        assert!(
            json["temple_custom"].get("cPerQuantity").is_none(),
            "the retired key must not be written back, got {json}",
        );
        assert_eq!(json["temple_custom"]["cPerRarity"], 0.75);
    }

    /// The salvage reaches the app log, because `log::` does not.
    ///
    /// `load`'s own invalid-file arm records the rule this follows: `log::` is
    /// unreachable in a shipped build, so anything the user has to know about
    /// their settings goes through `rejected` and out to `crate::app_log`. A
    /// silently emptied Custom table is exactly that — the player opens the
    /// preset and finds their numbers gone with nothing said.
    ///
    /// Fails if the push is dropped from `apply_to_state`: the block is still
    /// salvaged and nothing says so.
    #[test]
    fn a_salvaged_temple_block_is_reported_in_the_app_log() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"basic","temple_custom":{"rooms":{"gem":"quite a lot"}}}"#,
        )
        .expect("the rest of the file must still parse");

        let rejected = apply_to_state(&parsed, &test_app_state());

        assert_eq!(rejected.len(), 2, "one line per salvaged block: {rejected:?}");
        assert!(
            rejected
                .iter()
                .any(|line| line.contains("temple custom table was not a table")),
            "the table's own line: {rejected:?}",
        );
        assert!(
            rejected
                .iter()
                .any(|line| line.contains("temple preset was not a known preset")),
            "and the preset's: {rejected:?}",
        );
    }

    /// A `temple_preset` that is not one of the two known strings costs the
    /// preset choice and nothing else. Same rule, same reason.
    #[test]
    fn an_unknown_temple_preset_drops_only_that_field() {
        let parsed: Settings = serde_json::from_str(
            r#"{"server_url":"https://example.test","temple_preset":"basic"}"#,
        )
        .expect("the rest of the file must still parse");

        assert_eq!(parsed.server_url, "https://example.test");
        assert_eq!(*parsed.temple_preset, crate::temple::preset::Preset::Default);
        assert!(parsed.temple_preset.was_salvaged());
    }

    /// A refusal in a Custom table that is NOT the preset in force still
    /// reaches the user, and says which table it is about.
    ///
    /// Suppressing it would hide a fault in a file the player is expected to
    /// hand-edit: they would fix nothing, switch to Custom, and meet the same
    /// broken entry with no history of it. The repo's rule is that a flag is
    /// added, never that a finding is hidden. Fails if the prefix is dropped
    /// (the line would read as a live refusal) and fails if the warning is
    /// gated away entirely.
    #[test]
    fn a_refusal_in_a_table_that_is_not_in_force_says_so_rather_than_going_quiet() {
        let parsed: Settings = serde_json::from_str(
            r#"{"temple_preset":"default",
                "temple_custom":{"rooms":{"corruption":[null,null,-5]}}}"#,
        )
        .expect("a hand-edited file must still parse");

        let rejected = apply_to_state(&parsed, &test_app_state());

        assert_eq!(rejected.len(), 1, "got {rejected:?}");
        assert!(
            rejected[0].starts_with("(Custom table, not in force)"),
            "the line says which table it is about: {rejected:?}",
        );
        assert!(
            rejected[0].contains("corruption") && rejected[0].contains("tier 3"),
            "and still names the offending entry: {rejected:?}",
        );
    }

    /// A settings.json with NO temple field at all — every build before
    /// POE-171, and every fresh install — ranks on the Rush, not on zeros.
    ///
    /// The container-level `#[serde(default)]` fills the missing fields from
    /// `Settings::default()`, and `apply_to_state` recombines them into the one
    /// owner the module reads. Fails if either end stops going through the
    /// shipped defaults — a `Settings::default()` whose `temple_profile` drifts
    /// off `TempleProfileSettings::default()` would put every fresh install on
    /// a profile nobody chose, with no control on the page saying so.
    #[test]
    fn a_settings_file_with_no_temple_fields_loads_the_shipped_defaults() {
        let parsed: Settings = serde_json::from_str(r#"{"server_url":"https://kept.example"}"#)
            .expect("an older file must still parse");

        let state = test_app_state();
        let _ = apply_to_state(&parsed, &state);

        assert_eq!(
            *state.temple_state.settings.lock().unwrap(),
            crate::temple::slice::TempleSettings::default(),
        );
    }

    /// A settings.json written before POE-214 carries no `screen_scale`. It
    /// must load with the field absent, not fail the whole file (which would
    /// reset every unrelated preference in it). The attribute that holds here
    /// is the CONTAINER-level `#[serde(default)]` on `Settings` — it fills
    /// every missing field from `Settings::default()`, so this passes with or
    /// without the field-level one.
    #[test]
    fn a_settings_file_without_a_screen_scale_loads_with_none() {
        let parsed: Settings = serde_json::from_str(r#"{"server_url":"https://kept.example"}"#)
            .expect("an older file must still parse");
        assert_eq!(parsed.server_url, "https://kept.example");
        assert_eq!(parsed.screen_scale, None);

        let state = test_app_state();
        let _ = apply_to_state(&parsed, &state);

        assert!(
            state.screen.lock().unwrap().is_none(),
            "no stored scale means the slice stays unmeasured, not 1.0",
        );
    }

    /// A hand-edited scale that cannot describe a screen is refused at load and
    /// reported — one row per clause of `is_sane`, because a gate that dropped
    /// any single clause would still pass the others. Every consumer multiplies
    /// a rect by `ui_scale`, so loading a 0 would erase the answer rather than
    /// degrade it, and nothing downstream re-verifies this value the way the
    /// temple's reader re-verifies its own calibration.
    #[test]
    fn a_screen_scale_that_cannot_describe_a_screen_is_refused_and_reported() {
        for (width, height, ui_scale, what) in [
            (0_u32, 1080_u32, 0.9_f32, "a zero width"),
            (1920, 0, 0.9, "a zero height"),
            (1920, 1080, 0.0, "a zero ui_scale"),
            (1920, 1080, -1.0, "a negative ui_scale"),
            (1920, 1080, f32::NAN, "a NaN ui_scale"),
            (1920, 1080, f32::INFINITY, "an infinite ui_scale"),
        ] {
            let settings = Settings {
                screen_scale: Some(ScreenScaleSetting {
                    width,
                    height,
                    ui_scale,
                    measured_at_ms: 1_724_000_000_000,
                    // A file written before POE-237: the display is unknown, which is
                    // what `#[serde(default)]` fills in and what the prune falls back
                    // to comparing dimensions alone for.
                    monitor_id: 0,
                    origin: (0, 0),
                    client: [0, 0, width as i32, height as i32],
                    anchors: None,
                }),
                ..Settings::default()
            };
            let state = test_app_state();

            let rejected = apply_to_state(&settings, &state);

            assert!(
                state.screen.lock().unwrap().is_none(),
                "{what} must not reach the slice",
            );
            let line = rejected
                .iter()
                .find(|line| line.contains("screen scale"))
                .unwrap_or_else(|| panic!("{what} must be reported, not silently dropped"));
            assert!(
                line.contains(&format!("{width}x{height}")),
                "the line must name the refused value, got {line:?}",
            );
        }
    }

    /// The data-loss guard, and the case that motivates it: a session whose
    /// frame fit never lands still ends up with an `MercOcr` slice, which
    /// `from_state` projects to `None`. Any of the 33 unrelated
    /// `persist_settings` call sites then rewrites the whole file, so without
    /// the merge the remembered measurement is gone — silently, and for exactly
    /// the users who most need it.
    #[test]
    fn preserve_screen_scale_keeps_the_stored_measurement_when_this_session_only_ocr_fitted() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::MercOcr));
        let existing = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1200,
                ui_scale: 1.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1200],
                anchors: None,
            }),
            ..Settings::default()
        };

        let mut about_to_save = from_state(&state);
        assert_eq!(
            about_to_save.screen_scale, None,
            "precondition: the OCR estimate is not persistable",
        );

        preserve_screen_scale(&existing, &mut about_to_save);

        assert_eq!(
            about_to_save.screen_scale, existing.screen_scale,
            "an unmeasurable session must write back what it loaded",
        );
    }

    /// The other half: the merge is a floor, not a freeze. A frame measurement
    /// this session fills `from_state`'s field, so the stored value must NOT be
    /// merged over it — a frame measurement always replaces (`ssot::accepts`),
    /// whatever dimensions it measured.
    #[test]
    fn preserve_screen_scale_lets_a_fresh_measurement_replace_the_stored_one() {
        let state = test_app_state();
        *state.screen.lock().unwrap() = Some(crate::ssot::ScreenSlice {
            width: 2560,
            height: 1440,
            ui_scale: 1.25,
            source: crate::ssot::ScreenScaleSource::MercFrame,
            measured_at_ms: 1_724_000_600_000,
            monitor_id: 65_537,
            origin: (0, 0),
            verified_this_session: crate::ssot::verifies_the_screen(
                crate::ssot::ScreenScaleSource::MercFrame,
            ),
            client: [0, 0, 2560, 1440],
            anchors: None,
        });
        let existing = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1200,
                ui_scale: 1.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1200],
                anchors: None,
            }),
            ..Settings::default()
        };

        let mut about_to_save = from_state(&state);
        preserve_screen_scale(&existing, &mut about_to_save);

        let kept = about_to_save.screen_scale.expect("the measurement must be there");
        assert_eq!((kept.width, kept.height), (2560, 1440));
        assert_eq!(kept.ui_scale, 1.25);
        assert_eq!(kept.measured_at_ms, 1_724_000_600_000);
    }

    /// The drop path's whole point (POE-227): a save that is FORGETTING the
    /// geometry writes an empty field, even though `from_state` produces the
    /// same empty field a session with nothing to say produces.
    ///
    /// Fails the moment this composition is replaced by `crate::persist_settings`
    /// (or grows a `preserve_screen_scale` call), which is the one mistake that
    /// makes Recalibrate and the stale-monitor prune both silently no-ops: the
    /// owner would be cleared, the file would keep the stale value, and the
    /// next start would load it straight back.
    #[test]
    fn forget_screen_scale_empties_a_stored_measurement_instead_of_merging_it_back() {
        let state = test_app_state();
        // The post-drop owner: cleared by `ssot::drop_if_mismatched` /
        // `ssot::geometry_recalibrate` before the write.
        *state.screen.lock().unwrap() = None;
        let existing = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1200,
                ui_scale: 1.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1200],
                anchors: None,
            }),
            ..Settings::default()
        };
        let mut about_to_save = from_state(&state);

        forget_screen_scale(&existing, &mut about_to_save);

        assert_eq!(
            about_to_save.screen_scale, None,
            "a deliberate drop must reach the file, not be merged away",
        );
    }

    /// The other half: forgetting the geometry must not forget the geometry of
    /// our own WINDOWS. `from_state` leaves the window row and the five overlay
    /// rects `None` on purpose (their own save commands own them), so a drop
    /// path that skipped the carry-forward would wipe every overlay position
    /// the first time a monitor changed or Recalibrate was pressed.
    #[test]
    fn forget_screen_scale_keeps_the_window_and_overlay_rows() {
        let state = test_app_state();
        *state.screen.lock().unwrap() = None;
        let existing = Settings {
            window: Some(WindowSettings { x: 40, y: 60, width: 1280, height: 800, maximized: false }),
            comparator_overlay: Some(OverlaySettings {
                x: 1500,
                y: 200,
                width: 630,
                height: 250,
                enabled: true,
            }),
            ..Settings::default()
        };
        let mut about_to_save = from_state(&state);

        forget_screen_scale(&existing, &mut about_to_save);

        let window = about_to_save.window.expect("the window row must survive the drop");
        assert_eq!((window.x, window.y, window.width, window.height), (40, 60, 1280, 800));
        let comparator = about_to_save
            .comparator_overlay
            .expect("the comparator's rect must survive the drop");
        assert_eq!((comparator.x, comparator.y), (1500, 200));
    }

    /// A placement written by `set_widget_geometry` has to be there on the next
    /// start, so the whole chain is exercised: owner → [`from_state`] → the
    /// JSON text that actually reaches the disk → [`apply_to_state`] → owner.
    ///
    /// Every field is asserted separately because they are separately losable:
    /// the `x`/`y` pair is `i32` and the size pair is `u32`, so a field crossed
    /// in either projection puts the widget somewhere plausible rather than
    /// somewhere obviously wrong. Deliberately asymmetric numbers for the same
    /// reason — the host pair included, which is a THIRD `u32` pair to cross
    /// (POE-239) and the one whose loss is silent: a placement that comes back
    /// with an unknown host is never rebased, so a 4K rectangle simply pins to
    /// the edge of a 1080p monitor exactly as it did before the field existed.
    #[test]
    fn a_widget_placement_round_trips_through_state_and_the_file() {
        let saved_from = test_app_state();
        saved_from.widgets.lock().unwrap().insert(
            "temple.advice".to_string(),
            WidgetGeometry {
                x: 250,
                y: 41,
                width: 402,
                height: 203,
                visible: true,
                host_width: 3840,
                host_height: 2160,
            },
        );

        let text = serde_json::to_string(&from_state(&saved_from)).expect("must serialize");
        let parsed: Settings = serde_json::from_str(&text).expect("its own output must parse");
        let loaded_into = test_app_state();
        let _ = apply_to_state(&parsed, &loaded_into);

        let widgets = loaded_into.widgets.lock().unwrap();
        let placed = widgets
            .get("temple.advice")
            .copied()
            .expect("the placement must survive the file");
        assert_eq!(placed.x, 250);
        assert_eq!(placed.y, 41);
        assert_eq!(placed.width, 402);
        assert_eq!(placed.height, 203);
        assert!(placed.visible, "a shown widget must not come back hidden");
        assert_eq!(placed.host_width, 3840);
        assert_eq!(placed.host_height, 2160);
    }

    /// Every settings.json written before POE-239 has widget rows with no host
    /// size. They must load as UNKNOWN — the zero `rebase` refuses to scale
    /// against — rather than failing the file or, worse, defaulting to some
    /// plausible monitor and rebasing every existing placement on the next
    /// start.
    #[test]
    fn a_widget_row_written_before_the_host_size_existed_loads_with_an_unknown_host() {
        let parsed: Settings = serde_json::from_str(
            r#"{"widgets":{"temple.board":{"x":40,"y":60,"width":0,"height":0,"visible":true}}}"#,
        )
        .expect("a row without the host pair must still parse");

        let row = parsed.widgets.get("temple.board").copied().expect("the row must load");
        assert_eq!((row.x, row.y), (40, 60), "the placement itself is untouched");
        assert_eq!(
            (row.host_width, row.host_height),
            (0, 0),
            "0 is what the frontend reads as 'never rebase this row'",
        );
    }

    /// The Show checkbox is the half that is easy to lose: `false` is also
    /// `bool`'s default, so a field dropped from the projection reads as
    /// "hidden" on the way out and the widget silently reappears on the way
    /// back in.
    #[test]
    fn a_hidden_widget_comes_back_hidden() {
        let saved_from = test_app_state();
        saved_from.widgets.lock().unwrap().insert(
            "temple.board".to_string(),
            WidgetGeometry {
                x: 40,
                y: 40,
                width: 200,
                height: 200,
                visible: false,
                host_width: 0,
                host_height: 0,
            },
        );

        let text = serde_json::to_string(&from_state(&saved_from)).expect("must serialize");
        let parsed: Settings = serde_json::from_str(&text).expect("its own output must parse");
        let loaded_into = test_app_state();
        let _ = apply_to_state(&parsed, &loaded_into);

        assert_eq!(
            loaded_into.widgets.lock().unwrap().get("temple.board").map(|g| g.visible),
            Some(false),
            "the user's Show choice is the state, not a runtime flag",
        );
    }

    /// Every settings.json written before POE-225 has no `widgets` key. It must
    /// load as "nothing has been placed" — the `#[serde(default)]` — rather
    /// than failing the whole file and resetting every other preference in it.
    #[test]
    fn a_settings_file_without_widgets_loads_with_no_placements() {
        let parsed: Settings =
            serde_json::from_str(r#"{"server_url":"https://kept.example"}"#).expect("must parse");

        assert_eq!(parsed.server_url, "https://kept.example");
        assert!(parsed.widgets.is_empty());
    }

    /// The widget map is OWNED by an `AppState` mutex, so the save-time
    /// composition must let [`from_state`]'s copy stand — unlike the window and
    /// overlay rows, which no `AppState` mutex holds.
    ///
    /// Fails if `widgets` is ever added to [`persist_overlay_settings`], which
    /// would carry the file's stale placement back over the one
    /// `set_widget_geometry` just wrote and make every drag revert on the next
    /// save from any unrelated command.
    #[test]
    fn forget_screen_scale_does_not_carry_a_stale_widget_placement_back() {
        let state = test_app_state();
        *state.screen.lock().unwrap() = None;
        state.widgets.lock().unwrap().insert(
            "temple.board".to_string(),
            WidgetGeometry {
                x: 900,
                y: 120,
                width: 200,
                height: 200,
                visible: true,
                host_width: 0,
                host_height: 0,
            },
        );
        // What the file still says — the placement before the user dragged it.
        let existing = Settings {
            widgets: [(
                "temple.board".to_string(),
                WidgetGeometry {
                    x: 40,
                    y: 40,
                    width: 200,
                    height: 200,
                    visible: true,
                    host_width: 0,
                    host_height: 0,
                },
            )]
            .into_iter()
            .collect(),
            ..Settings::default()
        };
        let mut about_to_save = from_state(&state);

        forget_screen_scale(&existing, &mut about_to_save);

        assert_eq!(
            about_to_save.widgets.get("temple.board").map(|g| (g.x, g.y)),
            Some((900, 120)),
            "the owner's placement is what reaches the file, not the file's own",
        );
    }

    #[test]
    fn widgets_for_module_returns_only_that_module_s_placements() {
        let placed = WidgetGeometry {
            x: 1,
            y: 2,
            width: 3,
            height: 4,
            visible: true,
            host_width: 0,
            host_height: 0,
        };
        let widgets: std::collections::BTreeMap<String, WidgetGeometry> = [
            ("temple.advice".to_string(), placed),
            ("temple.board".to_string(), placed),
            ("mercenary.strip".to_string(), placed),
        ]
        .into_iter()
        .collect();

        let ids: Vec<String> = widgets_for_module(&widgets, "temple")
            .into_iter()
            .map(|entry| entry.id)
            .collect();

        assert_eq!(ids, vec!["temple.advice".to_string(), "temple.board".to_string()]);
    }

    /// The separator is part of the prefix. Without it a module named `temple`
    /// would collect a future `temple2`'s widgets and place them in the wrong
    /// window — the class of bug a bare `starts_with(module)` always has.
    #[test]
    fn widgets_for_module_does_not_collect_a_module_whose_name_merely_starts_the_same() {
        let widgets: std::collections::BTreeMap<String, WidgetGeometry> = [(
            "temple2.board".to_string(),
            WidgetGeometry {
                x: 1,
                y: 2,
                width: 3,
                height: 4,
                visible: true,
                host_width: 0,
                host_height: 0,
            },
        )]
        .into_iter()
        .collect();

        assert_eq!(widgets_for_module(&widgets, "temple"), vec![]);
    }

    /// A widget that has never been configured has no row, so the answer for a
    /// module nobody has placed yet is empty — not a seeded default. The
    /// frontend registry owns the shipped placement.
    #[test]
    fn widgets_for_module_answers_nothing_for_a_module_with_no_placements() {
        assert_eq!(widgets_for_module(&Default::default(), "temple"), vec![]);
    }

    /// The merge must not resurrect what the load refused. `apply_to_state`
    /// drops a hand-edited value that cannot describe a screen, which leaves
    /// the slice empty — and an empty slice is exactly the condition the merge
    /// fires on, so an ungated merge would write the bad value straight back
    /// out and make the refusal permanent noise instead of a one-off.
    #[test]
    fn preserve_screen_scale_drops_a_stored_value_that_cannot_describe_a_screen() {
        let existing = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1080,
                ui_scale: 0.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1080],
                anchors: None,
            }),
            ..Settings::default()
        };
        let mut about_to_save = Settings::default();

        preserve_screen_scale(&existing, &mut about_to_save);

        assert_eq!(
            about_to_save.screen_scale, None,
            "the load already refused this value; a save must not write it back",
        );
    }

    /// Why WI-B2 needs no stale-dimensions prune: `ssot::accepts` takes every
    /// frame fit, so the first one of the real screen replaces a value
    /// remembered at another monitor's size outright, and the same tick is
    /// worth a write. A prune at load would only be racing this.
    #[test]
    fn a_frame_measurement_of_a_different_screen_replaces_the_remembered_dimensions() {
        let state = test_app_state();
        let loaded = Settings {
            screen_scale: Some(ScreenScaleSetting {
                width: 1920,
                height: 1200,
                ui_scale: 1.0,
                measured_at_ms: 1_724_000_000_000,
                // A file written before POE-237: the display is unknown, which is
                // what `#[serde(default)]` fills in and what the prune falls back
                // to comparing dimensions alone for.
                monitor_id: 0,
                origin: (0, 0),
                client: [0, 0, 1920, 1200],
                anchors: None,
            }),
            ..Settings::default()
        };
        let _ = apply_to_state(&loaded, &state);

        let measured = crate::ssot::ScreenSlice {
            width: 2560,
            height: 1440,
            ui_scale: 1.25,
            source: crate::ssot::ScreenScaleSource::MercFrame,
            measured_at_ms: 1_724_000_600_000,
            monitor_id: 65_537,
            origin: (0, 0),
            client: [0, 0, 2560, 1440],
            verified_this_session: crate::ssot::verifies_the_screen(
                crate::ssot::ScreenScaleSource::MercFrame,
            ),
            anchors: None,
        };
        let record = {
            let mut slot = state.screen.lock().unwrap();
            crate::ssot::record_screen(&mut slot, measured)
        };

        let stored = from_state(&state)
            .screen_scale
            .expect("the new measurement must be persistable");
        assert_eq!((stored.width, stored.height), (2560, 1440));
        assert_eq!(stored.ui_scale, 1.25);
        assert_eq!(stored.measured_at_ms, 1_724_000_600_000);
        assert!(
            crate::ssot::should_remember_screen(record.changed, measured.source),
            "a screen this different from the remembered one is worth a write",
        );
    }

    /// A file written before POE-202 carries neither trade field. The
    /// auto-search must come up ON and the floor at "exactly as read" — a
    /// `bool`/`u8` default would give false and 0, which is a tier that does
    /// not exist.
    #[test]
    fn a_settings_file_without_the_trade_fields_loads_the_shipped_defaults() {
        let parsed: Settings = serde_json::from_str(r#"{"server_url":"https://kept.example"}"#)
            .expect("an older file must still parse");
        let state = test_app_state();

        let _ = apply_to_state(&parsed, &state);

        assert!(*state.merc.trade_auto.lock().unwrap(), "the auto-search ships on");
        assert_eq!(*state.merc.tier_floor.lock().unwrap(), 3);
    }

    /// A hand-edited 0 is a user asking for the loosest search there is.
    /// Clamped UP to the loosest tier that exists — resetting to the shipped 3
    /// would answer "as loose as possible" with the tightest query there is —
    /// and reported, because the file and the running value now disagree.
    #[test]
    fn a_tier_floor_below_the_lowest_tier_is_clamped_to_it_and_reported() {
        let settings = Settings { merc_tier_floor: 0, ..Settings::default() };
        let state = test_app_state();

        let rejected = apply_to_state(&settings, &state);

        assert_eq!(*state.merc.tier_floor.lock().unwrap(), 1);
        assert!(
            rejected.iter().any(|line| line.contains("tier floor 0") && line.contains("using 1")),
            "the disagreement must be surfaced: {rejected:?}",
        );
    }

    /// …and the other end, where the clamp goes the other way.
    #[test]
    fn a_tier_floor_above_the_highest_tier_is_clamped_to_it_and_reported() {
        let settings = Settings { merc_tier_floor: 9, ..Settings::default() };
        let state = test_app_state();

        let rejected = apply_to_state(&settings, &state);

        assert_eq!(*state.merc.tier_floor.lock().unwrap(), 3);
        assert!(
            rejected.iter().any(|line| line.contains("tier floor 9") && line.contains("using 3")),
            "the disagreement must be surfaced: {rejected:?}",
        );
    }

    /// The clamp must not touch a tier that IS a tier, and must say nothing
    /// about it — a rejection line for a legal value would train the user to
    /// ignore the list.
    #[test]
    fn a_tier_floor_inside_the_range_is_applied_as_written() {
        let settings = Settings { merc_tier_floor: 2, ..Settings::default() };
        let state = test_app_state();

        let rejected = apply_to_state(&settings, &state);

        assert_eq!(*state.merc.tier_floor.lock().unwrap(), 2);
        assert!(!rejected.iter().any(|line| line.contains("tier floor")), "{rejected:?}");
    }

    /// The two commands persist through this path, so a user who switches the
    /// auto-search off and loosens the floor must find both still set on the
    /// next launch.
    #[test]
    fn the_trade_toggle_and_floor_round_trip_through_state() {
        let state = test_app_state();
        *state.merc.trade_auto.lock().unwrap() = false;
        *state.merc.tier_floor.lock().unwrap() = 1;

        let saved = from_state(&state);
        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        assert!(!*reloaded.merc.trade_auto.lock().unwrap());
        assert_eq!(*reloaded.merc.tier_floor.lock().unwrap(), 1);
    }

    /// A settings file written before POE-199 carries the guide set only in
    /// the ADR-013 preference map. Loading it must move the user's choice
    /// across once, or every guide they switched off comes back on.
    #[test]
    fn a_pre_poe199_file_migrates_the_guide_set_out_of_the_prefs_map() {
        let settings = Settings {
            ui_prefs: [(
                crate::mercenary::sources::LEGACY_PREF_KEY.to_string(),
                "guide-a".to_string(),
            )]
            .into_iter()
            .collect(),
            ..Settings::default()
        };
        let state = test_app_state();

        let _ = apply_to_state(&settings, &state);

        assert_eq!(
            *state.merc.sources_off.lock().unwrap(),
            vec!["guide-a".to_string()],
        );
    }

    /// And it happens exactly once: the first save writes the typed field, and
    /// from then on the stale preference must not switch a guide the user has
    /// since turned back on off again.
    #[test]
    fn a_written_guide_set_outranks_the_stale_preference_on_the_next_load() {
        let state = test_app_state();
        *state.merc.sources_off.lock().unwrap() = Vec::new();
        let mut saved = from_state(&state);
        saved.ui_prefs.insert(
            crate::mercenary::sources::LEGACY_PREF_KEY.to_string(),
            "guide-a".to_string(),
        );
        assert_eq!(
            saved.merc_sources_off,
            Some(Vec::new()),
            "saving must turn the never-written None into a real value",
        );

        let reloaded = test_app_state();
        let _ = apply_to_state(&saved, &reloaded);

        assert!(
            reloaded.merc.sources_off.lock().unwrap().is_empty(),
            "the typed field said every guide is on — the old pref is ignored",
        );
    }

    /// A guide id this build does not know is dropped rather than failing the
    /// load, and the rejection is reported so the file and the running value
    /// disagreeing is visible.
    #[test]
    fn an_unknown_guide_in_the_file_is_dropped_and_reported() {
        let settings = Settings {
            merc_sources_off: Some(vec!["guide-b".to_string(), "guide-zzz".to_string()]),
            ..Settings::default()
        };
        let state = test_app_state();

        let rejected = apply_to_state(&settings, &state);

        assert_eq!(
            *state.merc.sources_off.lock().unwrap(),
            vec!["guide-b".to_string()],
        );
        assert!(
            rejected.iter().any(|line| line.contains("guide-zzz")),
            "the dropped id must be reported, got {rejected:?}",
        );
    }

    /// The echo is the value IN FORCE, not the value on disk.
    ///
    /// A rejected profile falls back to the default and the module ranks on it;
    /// echoing the file's NaN would show the user a control set to a number
    /// nothing is using. Fails if the seeding reads `settings` instead of the
    /// owner it just wrote.
    #[test]
    fn a_rejected_setting_is_echoed_as_the_value_actually_in_force() {
        let settings = Settings {
            temple_profile: crate::temple::slice::TempleProfileSettings {
                apex_score: f64::NAN,
                ..Default::default()
            },
            ..Settings::default()
        };
        let state = test_app_state();

        let _ = apply_to_state(&settings, &state);

        assert_eq!(
            state.temple.lock().unwrap().profile,
            crate::temple::slice::TempleProfileSettings::default(),
        );
    }

    /// A hand-edited file carrying a profile weight this build rejects must not
    /// become the running value. `apply_to_state` has no error channel, so the
    /// fallback is the only honest option — and a stored NaN would make every
    /// later ranking arbitrary with nothing on screen to say why. Fails if the
    /// field is copied through unvalidated.
    #[test]
    fn out_of_range_temple_settings_fall_back_instead_of_being_applied() {
        let settings = Settings {
            temple_profile: crate::temple::slice::TempleProfileSettings {
                apex_score: f64::NAN,
                ..Default::default()
            },
            ..Settings::default()
        };
        let state = test_app_state();

        let _ = apply_to_state(&settings, &state);

        let applied = state.temple_state.settings.lock().unwrap().clone();
        assert_eq!(
            applied.profile,
            crate::temple::slice::TempleProfileSettings::default(),
            "a NaN weight must not reach the ranking",
        );
    }

    /// The other half of the fallback: it is REPORTED. Without this the file
    /// says one profile, the module ranks on another, and nothing anywhere
    /// tells the user which of the two they are looking at.
    ///
    /// Fails if a rejection stops being returned, or if the line drops the
    /// field name or the validator's reason — both are what make the log line
    /// actionable rather than just alarming.
    #[test]
    fn a_rejected_temple_setting_is_reported_with_its_field_and_reason() {
        let settings = Settings {
            temple_profile: crate::temple::slice::TempleProfileSettings {
                apex_score: f64::NAN,
                ..Default::default()
            },
            ..Settings::default()
        };
        let state = test_app_state();

        let rejected = apply_to_state(&settings, &state);

        assert_eq!(rejected.len(), 1, "the bad field reports, got {rejected:?}");
        let profile = rejected
            .iter()
            .find(|line| line.contains("profile"))
            .expect("the profile rejection must name the field");
        assert!(
            profile.contains("apex_score") && profile.contains("using default"),
            "the line must carry the validator's own reason, got {profile:?}",
        );
    }

    /// A clean file reports nothing. Fails if `apply_to_state` reports on the
    /// happy path — a log line on every launch is noise that trains the user to
    /// ignore the one that matters.
    #[test]
    fn a_settings_file_this_build_accepts_reports_no_rejections() {
        let state = test_app_state();

        assert!(apply_to_state(&Settings::default(), &state).is_empty());
    }

    /// A `modules` value of the wrong SHAPE must cost only that field. Serde
    /// aborts the whole struct on a field error and `load` then falls back to
    /// `Settings::default()` — so without the tolerant reader, one bad map
    /// wipes every unrelated preference in the file.
    #[test]
    fn a_wrong_typed_modules_value_does_not_discard_the_rest_of_the_file() {
        let json = r#"{"server_url":"https://kept.example","modules":{"x":"yes"}}"#;

        let parsed: Settings = serde_json::from_str(json).expect("the file must still parse");

        assert_eq!(parsed.server_url, "https://kept.example");
        assert!(parsed.modules.is_empty(), "the unreadable entry is dropped");
    }

    /// One bad ENTRY must cost only that entry, not its valid siblings — a
    /// whole-map typed deserialize fails as a unit, which would erase the
    /// user's real choices next persist (delta absent → default reasserted).
    #[test]
    fn a_bad_modules_entry_does_not_erase_the_valid_ones() {
        let json =
            r#"{"server_url":"https://kept.example","modules":{"mercenary":true,"future_mod":"on"}}"#;

        let parsed: Settings = serde_json::from_str(json).expect("the file must still parse");

        assert_eq!(
            parsed.modules.get("mercenary"),
            Some(&true),
            "the valid bool entry survives its bad sibling"
        );
        assert!(!parsed.modules.contains_key("future_mod"), "the non-bool entry is dropped");
    }

    /// Same rule for an explicit null — the shape a hand-edited or
    /// partially-written settings file most easily ends up with.
    #[test]
    fn a_null_modules_value_does_not_discard_the_rest_of_the_file() {
        let json = r#"{"server_url":"https://kept.example","modules":null}"#;

        let parsed: Settings = serde_json::from_str(json).expect("the file must still parse");

        assert_eq!(parsed.server_url, "https://kept.example");
        assert!(parsed.modules.is_empty(), "null means no choices, not a broken file");
    }

    /// Overlay settings must survive the from_state→persist_overlay→save cycle.
    /// Regression test: from_state returns None for overlays (they're not in AppState),
    /// so persist_overlay_settings must copy them from the existing file.
    #[test]
    fn test_overlay_settings_survive_persist_cycle() {
        let existing = Settings {
            compass_overlay: Some(OverlaySettings { x: 50, y: 60, width: 400, height: 350, enabled: true }),
            pathstrip_overlay: Some(OverlaySettings { x: 100, y: 200, width: 500, height: 200, enabled: true }),
            comparator_overlay: Some(OverlaySettings { x: 10, y: 20, width: 630, height: 250, enabled: false }),
            timer_overlay: Some(OverlaySettings { x: 200, y: 500, width: 160, height: 50, enabled: true }),
            mercenary_overlay: Some(OverlaySettings { x: 300, y: 40, width: 460, height: 150, enabled: true }),
            ..Settings::default()
        };

        // Simulate from_state (overlays are None)
        let mut target = Settings::default();
        assert!(target.compass_overlay.is_none());
        assert!(target.pathstrip_overlay.is_none());
        assert!(target.timer_overlay.is_none());
        assert!(target.mercenary_overlay.is_none());

        // persist_overlay_settings must restore them
        super::persist_overlay_settings(&existing, &mut target);

        let compass = target.compass_overlay.expect("compass_overlay lost during persist cycle");
        assert_eq!(compass.x, 50);
        assert_eq!(compass.y, 60);
        assert_eq!(compass.width, 400);
        assert_eq!(compass.height, 350);
        assert!(compass.enabled);

        let pathstrip = target.pathstrip_overlay.expect("pathstrip_overlay lost during persist cycle");
        assert_eq!(pathstrip.x, 100);
        assert_eq!(pathstrip.width, 500);

        let comparator = target.comparator_overlay.expect("comparator_overlay lost during persist cycle");
        assert_eq!(comparator.x, 10);
        assert!(!comparator.enabled);

        let timer = target.timer_overlay.expect("timer_overlay lost during persist cycle");
        assert_eq!(timer.x, 200);
        assert_eq!(timer.width, 160);
        assert!(timer.enabled);

        let mercenary = target
            .mercenary_overlay
            .expect("mercenary_overlay lost during persist cycle");
        assert_eq!(mercenary.x, 300);
        assert_eq!(mercenary.width, 460);
        assert!(mercenary.enabled);
    }

    fn stored_frame_measurement() -> ScreenScaleSetting {
        ScreenScaleSetting {
            width: 1920,
            height: 1200,
            ui_scale: 1.0,
            measured_at_ms: 1_724_000_000_000,
            monitor_id: 0,
            origin: (0, 0),
            client: [0, 0, 1920, 1200],
            anchors: None,
        }
    }

    fn closing_window() -> WindowSettings {
        WindowSettings { x: 200, y: 300, width: 1024, height: 768, maximized: false }
    }

    /// N2: the close save used to skip the screen-scale merge, so closing after
    /// an OCR-only session erased the remembered measurement.
    #[test]
    fn close_save_keeps_the_stored_measurement_when_this_session_only_ocr_fitted() {
        let state = test_app_state();
        *state.screen.lock().unwrap() =
            Some(measured_screen(crate::ssot::ScreenScaleSource::MercOcr));
        let existing = Settings { screen_scale: Some(stored_frame_measurement()), ..Settings::default() };
        let session = from_state(&state);
        assert_eq!(session.screen_scale, None, "precondition: the OCR estimate is not persistable");

        let saved = close_save_settings(&existing, session, closing_window());

        assert_eq!(saved.screen_scale, existing.screen_scale);
    }

    #[test]
    fn close_save_carries_the_stored_overlay_rows() {
        let compass = OverlaySettings { x: 50, y: 60, width: 400, height: 350, enabled: true };
        let existing = Settings {
            compass_overlay: Some(compass.clone()),
            proxy_url: "socks5h://127.0.0.1:1080".into(),
            ..Settings::default()
        };

        let saved = close_save_settings(&existing, Settings::default(), closing_window());

        let kept = saved.compass_overlay.expect("compass_overlay lost");
        assert_eq!((kept.x, kept.y, kept.width, kept.height), (compass.x, compass.y, compass.width, compass.height));
        assert_eq!(saved.proxy_url, existing.proxy_url);
    }

    #[test]
    fn close_save_writes_this_sessions_window_over_the_stored_one() {
        let existing = Settings {
            window: Some(WindowSettings { x: 0, y: 0, width: 800, height: 600, maximized: true }),
            ..Settings::default()
        };

        let saved = close_save_settings(&existing, Settings::default(), closing_window());

        let win = saved.window.expect("window row lost");
        assert_eq!((win.x, win.y, win.width, win.height, win.maximized), (200, 300, 1024, 768, false));
    }

    /// Window settings must not overwrite overlay settings in the save cycle.
    /// Regression guard: if persist_overlay_settings were ever called AFTER
    /// s.window = Some(...), it would overwrite the freshly set window settings
    /// with the file's stale version. Correct order: persist_overlay THEN set window.
    #[test]
    fn test_window_settings_not_overwritten_by_overlay_persist() {
        let existing = Settings {
            window: Some(WindowSettings { x: 0, y: 0, width: 800, height: 600, maximized: false }),
            compass_overlay: Some(OverlaySettings { x: 50, y: 60, width: 400, height: 350, enabled: true }),
            ..Settings::default()
        };

        let mut target = Settings::default();
        // Simulate the on-close save order: persist_overlay THEN set window
        super::persist_overlay_settings(&existing, &mut target);
        target.window = Some(WindowSettings { x: 200, y: 300, width: 1024, height: 768, maximized: false });

        // Window should be the NEW value, not the existing file value
        let win = target.window.expect("window settings lost");
        assert_eq!(win.x, 200);
        assert_eq!(win.width, 1024);

        // Overlay should still be from existing file
        let compass = target.compass_overlay.expect("compass_overlay lost");
        assert_eq!(compass.x, 50);
    }

    // --- removed lab-region settings migration (POE-268) -------------------

    /// Old settings may still contain the retired region fields. Serde ignores
    /// them, and the next write must not recreate either field.
    #[test]
    fn retired_lab_region_settings_are_read_and_dropped() {
        let old = r#"{
            "server_url": "https://example.invalid",
            "gem_region": {"x": 118, "y": 64, "w": 702, "h": 91},
            "font_region": {"x": 17, "y": 23, "w": 590, "h": 390}
        }"#;
        let parsed: Settings = serde_json::from_str(old).expect("retired fields must not break load");

        assert_eq!(parsed.server_url, "https://example.invalid");
        let rewritten = serde_json::to_string(&parsed).expect("settings must remain writable");
        assert!(!rewritten.contains("gem_region"), "retired gem region must stay gone: {rewritten}");
        assert!(!rewritten.contains("font_region"), "retired font region must stay gone: {rewritten}");
    }

    /// A pre-POE-268 screen-scale record had no client or anchors. It means a
    /// fullscreen capture of the stored dimensions and starts with no learned
    /// module placement.
    #[test]
    fn an_old_screen_scale_record_defaults_client_to_the_capture() {
        let old = r#"{
            "width": 1920,
            "height": 1080,
            "ui_scale": 0.9,
            "measured_at_ms": 1724000000000,
            "monitor_id": 0,
            "origin": [0, 0]
        }"#;
        let parsed: ScreenScaleSetting =
            serde_json::from_str(old).expect("old screen-scale fields must still load");

        assert_eq!(parsed.client, [0, 0, 1920, 1080]);
        assert_eq!(parsed.anchors, None);
    }

    /// Every grouped lab, compass and trade field at a non-default, mutually
    /// distinct value, with the three neighbours that bound the groups set too.
    fn wire_fixture_settings() -> Settings {
        let mut s = Settings::default();
        s.client_txt_path = "C:/PoE/logs/Client.txt".into();
        s.server_url = "https://fixture.invalid".into();
        s.lab_overlays_enabled = false;
        s.timer_bg_opacity = Some(0.5);
        s.timer_text_stroke = Some(false);
        s.trade.trade_stale_warn_secs = 121;
        s.trade.trade_stale_critical_secs = 601;
        s.trade.trade_auto_refresh_secs = 901;
        s.trade.auto_trade_enabled = true;
        s.compass.compass_mode = "fixture-mode".into();
        s.compass.compass_strategy = "fixture-strategy".into();
        s.compass.compass_difficulty = "fixture-difficulty".into();
        s.compass.shrine_warn_enabled = false;
        s.compass.shrine_warn_size = "fixture-size".into();
        s.compass.shrine_warn_corner = "fixture-corner".into();
        s.compass.shrine_warn_on_take = "fixture-on-take".into();
        s.lab.lab_mode = "Dedication".into();
        s.lab.autoclear_minutes = 7;
        s.lab.dedication_pool = "transfigured".into();
        s.lab.dedication_variant = "21/20".into();
        s.lab.normal_variant = "1/0".into();
        s.lab.show_low_confidence = false;
        s
    }

    #[test]
    fn settings_json_keeps_its_flat_wire_shape() {
        let fixture = include_str!("../../tests/fixtures/settings/settings-wire-shape.json");
        assert_eq!(
            serde_json::to_string_pretty(&wire_fixture_settings()).unwrap(),
            fixture.trim_end_matches('\n'),
        );
    }

    /// A settings file that names none of the grouped fields.
    fn settings_file_without_grouped_fields() -> Settings {
        serde_json::from_str(r#"{"server_url":"https://fixture.invalid"}"#).unwrap()
    }

    macro_rules! absent_key_loads {
        ($($name:ident: $($field:ident).+ == $literal:expr;)*) => {$(
            #[test]
            fn $name() {
                assert_eq!(settings_file_without_grouped_fields().$($field).+, $literal);
            }
        )*};
    }

    absent_key_loads! {
        a_settings_file_without_lab_mode_loads_normal: lab.lab_mode == "Normal";
        a_settings_file_without_autoclear_minutes_loads_2: lab.autoclear_minutes == 2;
        a_settings_file_without_dedication_pool_loads_skill: lab.dedication_pool == "skill";
        a_settings_file_without_dedication_variant_loads_21_23: lab.dedication_variant == "21/23";
        a_settings_file_without_normal_variant_loads_20_20: lab.normal_variant == "20/20";
        a_settings_file_without_show_low_confidence_loads_false: lab.show_low_confidence == false;
        a_settings_file_without_compass_mode_loads_minimap: compass.compass_mode == "minimap";
        a_settings_file_without_compass_strategy_loads_darkshrines_on_route: compass.compass_strategy == "darkshrines-on-route";
        a_settings_file_without_compass_difficulty_loads_uber: compass.compass_difficulty == "Uber";
        a_settings_file_without_shrine_warn_enabled_loads_true: compass.shrine_warn_enabled == true;
        a_settings_file_without_shrine_warn_size_loads_medium: compass.shrine_warn_size == "medium";
        a_settings_file_without_shrine_warn_corner_loads_bottom_right: compass.shrine_warn_corner == "bottom-right";
        a_settings_file_without_shrine_warn_on_take_loads_green: compass.shrine_warn_on_take == "green";
        a_settings_file_without_trade_stale_warn_secs_loads_120: trade.trade_stale_warn_secs == 120;
        a_settings_file_without_trade_stale_critical_secs_loads_600: trade.trade_stale_critical_secs == 600;
        a_settings_file_without_trade_auto_refresh_secs_loads_900: trade.trade_auto_refresh_secs == 900;
        a_settings_file_without_auto_trade_enabled_loads_false: trade.auto_trade_enabled == false;
    }

    /// `state` saved through `from_state` and the JSON file, then loaded onto a
    /// fresh state through `apply_to_state` — the restart path.
    fn restarted_from(state: &crate::AppState) -> crate::AppState {
        let json = serde_json::to_string(&from_state(state)).unwrap();
        let loaded: Settings = serde_json::from_str(&json).unwrap();
        let fresh = test_app_state();
        assert!(apply_to_state(&loaded, &fresh).is_empty());
        fresh
    }

    macro_rules! state_round_trip {
        ($($name:ident: $owner:ident.$field:ident = $value:expr;)*) => {$(
            #[test]
            fn $name() {
                let state = test_app_state();
                state.$owner.lock().unwrap().$field = $value.into();
                let restarted = restarted_from(&state);
                assert_eq!(restarted.$owner.lock().unwrap().$field, $value);
            }
        )*};
    }

    // `shrine_warn_enabled` uses the value that differs from `test_app_state`'s,
    // so a dropped mapping line cannot pass by accident.
    state_round_trip! {
        compass_mode_survives_a_restart: compass_settings.compass_mode = "fixture-mode";
        compass_strategy_survives_a_restart: compass_settings.compass_strategy = "fixture-strategy";
        compass_difficulty_survives_a_restart: compass_settings.compass_difficulty = "fixture-difficulty";
        shrine_warn_enabled_survives_a_restart: compass_settings.shrine_warn_enabled = false;
        shrine_warn_size_survives_a_restart: compass_settings.shrine_warn_size = "fixture-size";
        shrine_warn_corner_survives_a_restart: compass_settings.shrine_warn_corner = "fixture-corner";
        shrine_warn_on_take_survives_a_restart: compass_settings.shrine_warn_on_take = "fixture-on-take";
        trade_stale_warn_secs_survives_a_restart: trade_settings.trade_stale_warn_secs = 121u32;
        trade_stale_critical_secs_survives_a_restart: trade_settings.trade_stale_critical_secs = 601u32;
        trade_auto_refresh_secs_survives_a_restart: trade_settings.trade_auto_refresh_secs = 901u32;
        auto_trade_enabled_survives_a_restart: trade_settings.auto_trade_enabled = true;
    }

    macro_rules! lab_round_trip {
        ($($name:ident: $field:ident = $value:expr;)*) => {$(
            #[test]
            fn $name() {
                let state = test_app_state();
                state.lab_settings.lock().unwrap().$field = $value.into();
                let restarted = restarted_from(&state);
                assert_eq!(restarted.lab_settings.lock().unwrap().$field, $value);
            }
        )*};
    }

    lab_round_trip! {
        lab_mode_survives_a_restart: lab_mode = "Dedication";
        autoclear_minutes_survives_a_restart: autoclear_minutes = 7u32;
        dedication_pool_survives_a_restart: dedication_pool = "transfigured";
        dedication_variant_survives_a_restart: dedication_variant = "21/20";
        normal_variant_survives_a_restart: normal_variant = "1/0";
        show_low_confidence_survives_a_restart: show_low_confidence = false;
    }

    mod keep_happy {
        use super::*;

        /// The `show_all_lens_feeders` value the next save writes after a
        /// settings file holding `file` is loaded, applied and restarted.
        fn lens_feeders_choice_written_after_restart(name: &str, file: &str) -> Option<serde_json::Value> {
            let dir = fresh_test_dir(name);
            let path = dir.join(SETTINGS_FILENAME);
            fs::write(&path, file).unwrap();
            let loaded = load_from(&path).expect("settings file parses");
            let state = test_app_state();
            assert!(apply_to_state(&loaded, &state).is_empty());
            let restarted = restarted_from(&state);
            save_to(&path, &from_state(&restarted)).unwrap();
            let written: serde_json::Value = serde_json::from_str(&fs::read_to_string(&path).unwrap()).unwrap();
            let _ = fs::remove_dir_all(&dir);
            written.get("show_all_lens_feeders").cloned()
        }

        #[test]
        fn the_all_lens_feeders_choice_written_after_a_restart_is_the_loaded_one() {
            let fresh = serde_json::to_string(&Settings::default()).unwrap();
            let rows: [(&str, &str, bool); 4] = [
                ("lens_feeders_absent", r#"{"server_url":"https://fixture.invalid"}"#, false),
                ("lens_feeders_fresh", fresh.as_str(), false),
                (
                    "lens_feeders_false",
                    r#"{"server_url":"https://fixture.invalid","show_all_lens_feeders":false}"#,
                    false,
                ),
                (
                    "lens_feeders_true",
                    r#"{"server_url":"https://fixture.invalid","show_all_lens_feeders":true}"#,
                    true,
                ),
            ];
            for (name, file, expected) in rows {
                assert_eq!(
                    lens_feeders_choice_written_after_restart(name, file),
                    Some(serde_json::Value::Bool(expected)),
                    "row {name}",
                );
            }
        }

        // keep:happy — AC-3: the Settings row shows the binding the owner holds.
        #[test]
        fn the_read_exchange_binding_echoes_through_ssot() {
            let state = test_app_state();
            *state.exchange_read.lock().unwrap() = custom_exchange_read();
            let json = serde_json::to_value(crate::ssot::build_snapshot(&state)).unwrap();
            assert_eq!(
                json["exchangeRead"],
                serde_json::json!({"shortcut": {"key": 5, "shift": false, "ctrl": false, "alt": true}}),
            );
        }

        // keep:happy — POE-415 WI-2: a Consolidation choice the player sets
        // through `temple_set_config` is what the next launch reads and what
        // the slice the page renders from echoes.
        #[test]
        fn a_resident_carry_consolidation_set_through_the_config_command_is_what_the_next_launch_echoes() {
            use crate::temple::strategy::{Consolidation, TempleConfig};
            // The command argument exactly as the webview sends it.
            let config: TempleConfig = serde_json::from_value(serde_json::json!({
                "artefactsOfTheVaal": true,
                "scarabOfTimelines": false,
                "consolidation": "residentCarry",
            }))
            .expect("the command argument parses");
            let state = test_app_state();
            // `temple_set_config`'s write, then `persist_settings`' save.
            state.temple_state.settings.lock().unwrap().config = config;
            let dir = fresh_test_dir("temple_consolidation_restart");
            let path = dir.join(SETTINGS_FILENAME);
            save_to(&path, &from_state(&state)).unwrap();

            let loaded = load_from(&path).expect("the saved file parses");
            let reloaded = test_app_state();
            assert!(apply_to_state(&loaded, &reloaded).is_empty());
            let _ = fs::remove_dir_all(&dir);

            assert_eq!(loaded.temple_config.consolidation, Some(Consolidation::ResidentCarry));
            assert_eq!(
                reloaded.temple_state.settings.lock().unwrap().config.consolidation,
                Some(Consolidation::ResidentCarry),
            );
            let slice = serde_json::to_value(&*reloaded.temple.lock().unwrap()).unwrap();
            assert_eq!(slice["config"]["consolidation"], serde_json::json!("residentCarry"));
        }
    }


    fn base_for_saved(saved: &str) -> String {
        let state = test_app_state();
        let field = &state.server_url;
        *field.lock().unwrap() = saved.into();
        server_base(&state)
    }

    #[test]
    fn server_base_trims_a_trailing_slash() {
        assert_eq!(base_for_saved("https://saved.example/"), "https://saved.example");
    }

    #[test]
    fn server_base_keeps_a_url_without_a_slash() {
        assert_eq!(base_for_saved("https://saved.example"), "https://saved.example");
    }

    #[test]
    fn server_base_trims_every_trailing_slash() {
        assert_eq!(base_for_saved("https://saved.example//"), "https://saved.example");
    }

    /// Per-file counts, not file exemptions: a restored direct read next to an
    /// allowed one (e.g. trade submit beside the AppStatus projection in
    /// lib.rs) still fails. Whitespace is stripped so reads split across lines
    /// count too.
    #[test]
    fn server_url_is_read_only_through_server_base() {
        fn walk(dir: &Path, files: &mut Vec<PathBuf>) {
            for entry in fs::read_dir(dir).unwrap() {
                let path = entry.unwrap().path();
                if path.is_dir() {
                    walk(&path, files);
                } else if path.extension().is_some_and(|e| e == "rs") {
                    files.push(path);
                }
            }
        }
        let src = Path::new(env!("CARGO_MANIFEST_DIR")).join("src");
        let mut files = Vec::new();
        walk(&src, &mut files);
        assert!(files.len() > 10, "source walk found only {} files", files.len());
        let lock_read = concat!(".server", "_url.lock()");
        let build_default = concat!("option_env!(\"POE_", "SERVER_URL\")");
        let mut lock_reads = std::collections::BTreeMap::new();
        let mut default_reads = std::collections::BTreeMap::new();
        for path in &files {
            let text: String = fs::read_to_string(path).unwrap().chars().filter(|c| !c.is_whitespace()).collect();
            let rel = path.strip_prefix(&src).unwrap().to_string_lossy().replace('\\', "/");
            let locks = text.matches(lock_read).count();
            if locks > 0 {
                lock_reads.insert(rel.clone(), locks);
            }
            let defaults = text.matches(build_default).count();
            if defaults > 0 {
                default_reads.insert(rel, defaults);
            }
        }
        let expected_locks: std::collections::BTreeMap<String, usize> =
            [("settings/mod.rs".to_string(), 3), ("lib.rs".to_string(), 1)].into();
        assert_eq!(lock_reads, expected_locks, "read server_url through settings::server_base");
        let expected_defaults: std::collections::BTreeMap<String, usize> =
            [("settings/mod.rs".to_string(), 1)].into();
        assert_eq!(default_reads, expected_defaults, "use settings::DEFAULT_SERVER_URL");
    }

    mod ocr_regions {
        use super::*;
        use crate::ssot::{ManualRegions, OcrRegionsMode, OcrRegionsSetting, ScreenRef};

        mod keep_critical {
            use super::*;

            fn hand_placed_set() -> OcrRegionsSetting {
                OcrRegionsSetting {
                    mode: OcrRegionsMode::Manual,
                    manual: Some(ManualRegions {
                        set_on: ScreenRef { width: 3440, height: 1440, origin: [0, 0], at_ms: 1_732_400_000_000 },
                        edited: true,
                        lab_gem: Some([0, 0, 3440, 64]),
                        lab_font: Some([1820, 293, 888, 908]),
                        lab_gem_slots: None,
                        temple_panel: Some([1451, 4, 544, 454]),
                        merc_panel: None,
                    }),
                }
            }

            /// Irreversible consequence: Recalibrate and the stale-monitor
            /// prune save through this chain, and losing the Manual set there
            /// silently deletes the player's hand-placed regions for good.
            #[test]
            fn a_screen_scale_drop_saves_and_reloads_the_manual_set_unchanged() {
                let dir = fresh_test_dir("ocr_regions_drop_chain");
                let path = dir.join(SETTINGS_FILENAME);
                let state = test_app_state();
                *state.ocr_regions.lock().unwrap() = hand_placed_set();
                let existing = Settings {
                    screen_scale: Some(ScreenScaleSetting {
                        width: 3440,
                        height: 1440,
                        ui_scale: 1.2,
                        measured_at_ms: 1_732_400_000_000,
                        monitor_id: 1,
                        origin: (0, 0),
                        client: [0, 0, 3440, 1440],
                        anchors: None,
                    }),
                    ..Settings::default()
                };

                let mut target = from_state(&state);
                forget_screen_scale(&existing, &mut target);
                save_to(&path, &target).unwrap();
                let loaded = load_from(&path).unwrap();
                let _ = fs::remove_dir_all(&dir);

                assert_eq!(loaded.ocr_regions, hand_placed_set());
                assert_eq!(loaded.screen_scale, None);
            }

            /// Irreversible consequence: a settings file written before
            /// `ocr_regions` existed that loads as anything but Auto, or loses
            /// a field on its first save, corrupts every existing user's
            /// settings on upgrade.
            #[test]
            fn a_settings_file_without_ocr_regions_loads_auto_and_round_trips_every_field() {
                let fixture_path = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/settings/ocr-regions-upgrade.json");
                let fixture: serde_json::Value = serde_json::from_str(&fs::read_to_string(&fixture_path).unwrap()).unwrap();
                assert!(fixture.get("ocr_regions").is_none(), "the fixture is a pre-ocr_regions file");
                let dir = fresh_test_dir("ocr_regions_upgrade");
                let path = dir.join(SETTINGS_FILENAME);

                let upgraded = load_from(&fixture_path).unwrap();
                save_to(&path, &upgraded).unwrap();
                let reloaded = load_from(&path).unwrap();
                let _ = fs::remove_dir_all(&dir);

                assert_eq!(upgraded.ocr_regions, OcrRegionsSetting { mode: OcrRegionsMode::Auto, manual: None });
                let mut written: serde_json::Value =
                    serde_json::from_str(&serde_json::to_string(&reloaded).unwrap()).unwrap();
                written.as_object_mut().unwrap().remove("ocr_regions");
                assert_eq!(written, fixture, "every pre-existing field survives load -> save -> load");
            }

            /// Silent consequence: a Manual save committed to `AppState`
            /// outside the write lock lets a concurrent whole-file save write
            /// the old set back, so the app reads with the new set while the
            /// file keeps the old one and the next launch loses the edits.
            #[test]
            fn a_manual_save_racing_whole_file_saves_leaves_the_file_and_state_on_the_saved_set() {
                use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
                const N: usize = 200;
                let live = ScreenRef { width: 3440, height: 1440, origin: [0, 0], at_ms: 1_732_500_000_000 };
                let set = |x: i32| ManualRegions {
                    set_on: ScreenRef { at_ms: 1, ..live },
                    edited: false,
                    lab_gem: None,
                    lab_font: Some([x, 293, 888, 908]),
                    lab_gem_slots: None,
                    temple_panel: None,
                    merc_panel: None,
                };
                let dir = fresh_test_dir("ocr_regions_commit_under_lock");
                let path = dir.join(SETTINGS_FILENAME);
                let state = test_app_state();
                *state.game_monitor.lock().unwrap() =
                    Some(crate::capture::GameMonitor { id: 1, x: 0, y: 0, width: 3440, height: 1440 });
                *state.ocr_regions.lock().unwrap() = OcrRegionsSetting { mode: OcrRegionsMode::Manual, manual: Some(set(837)) };
                save_to(&path, &from_state(&state)).unwrap();
                let stop = AtomicBool::new(false);
                let competing_saves = AtomicUsize::new(0);

                let (mismatches, competing_saves_during_loop, competing_errors) = std::thread::scope(|scope| {
                    let competitor = scope.spawn(|| {
                        let mut errors = Vec::new();
                        while !stop.load(Ordering::Relaxed) {
                            match update_at(&path, |loaded| loaded.unwrap_or_default(), |existing| {
                                let mut target = from_state(&state);
                                merge_stored_rows(existing, &mut target);
                                target
                            }) {
                                Ok(()) => {
                                    competing_saves.fetch_add(1, Ordering::SeqCst);
                                }
                                Err(e) => errors.push(e),
                            }
                        }
                        errors
                    });
                    let mut mismatches = Vec::new();
                    for i in 0..N {
                        let placed = set(if i % 2 == 0 { 1820 } else { 1700 });
                        let result = crate::ssot::regions::save_manual_regions_at(&state, Some(&path), placed, Some(live));
                        let want = OcrRegionsSetting {
                            mode: OcrRegionsMode::Manual,
                            manual: Some(ManualRegions { set_on: live, edited: true, ..placed }),
                        };
                        let file = load_from(&path).map(|s| s.ocr_regions).ok();
                        let held = *state.ocr_regions.lock().unwrap();
                        if result.is_err() || file != Some(want) || held != want {
                            mismatches.push((i, result, file, held));
                        }
                    }
                    let competing_saves_during_loop = competing_saves.load(Ordering::SeqCst);
                    stop.store(true, Ordering::Relaxed);
                    (mismatches, competing_saves_during_loop, competitor.join().unwrap())
                });
                let _ = fs::remove_dir_all(&dir);

                assert!(competing_errors.is_empty(), "the competing whole-file writer failed: {competing_errors:?}");
                assert!(
                    competing_saves_during_loop > 0,
                    "the competing whole-file writer never saved while the {N} Manual saves ran"
                );
                assert!(
                    mismatches.is_empty(),
                    "{} of {N} saves left the file or AppState off the saved set; first: {:?}",
                    mismatches.len(),
                    mismatches.first()
                );
            }
        }
    }
}
