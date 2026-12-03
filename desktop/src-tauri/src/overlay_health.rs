//! Overlay self-heal: a widget window that should be on screen but is not.
//!
//! Observed 2026-11-29: every lab overlay stopped showing during a lab run.
//! The window still existed (the main-window reload's teardown found it), the
//! lab page's JavaScript still ran (the compass logged rooms seconds before),
//! no `show()` had failed, and an alt-tab away and back did not bring it back.
//! A main-window reload, which rebuilds every overlay window, did.
//!
//! The focus poller checks after a held-focus gain and every
//! [`HEALTH_CHECK_TICKS`] ticks thereafter. Readback samples visibility,
//! `WS_EX_TOPMOST` and actual order relative to the game. The route's
//! heartbeat, sent by `routes/overlay/+layout.svelte` about every 10 s, says
//! whether a `requestAnimationFrame` probe fired. [`decide`] turns that into
//! one action per window: re-assert topmost first (also re-showing for
//! visibility, style and heartbeat faults); rebuild through the main window's
//! driver if the fault is present at a later check, at most once per
//! [`REBUILD_COOLDOWN`].
//!
//! Whether WebView2 runs frames for a window this app hid is not settled by
//! the code we depend on: Tauri's window hide is a tao `ShowWindow(SW_HIDE)`
//! that never touches the WebView2 controller's `IsVisible`
//! (tauri-runtime-wry 2.10.1 `WindowMessage::Hide`), so a probe started
//! while the window was hidden may or may not fire. So a heartbeat counts only
//! if its probe STARTED after this module last saw the window visible (or last
//! re-asserted it), plus the probe's own timeout.

use std::collections::HashMap;
use std::sync::Mutex;
use std::time::{Duration, Instant};

/// The focus poller ticks once a second; a check every five lets a re-assert
/// land before the next check judges it.
#[cfg_attr(not(windows), allow(dead_code))]
pub(crate) const HEALTH_CHECK_TICKS: u32 = 5;

#[cfg(any(test, windows))]
pub(crate) fn health_cadence(
    ticks_since_check: u32,
    gain_detected: bool,
    delayed_gain: bool,
) -> (u32, bool) {
    let elapsed = ticks_since_check + 1;
    if !gain_detected && (delayed_gain || elapsed >= HEALTH_CHECK_TICKS) {
        return (0, true);
    }
    (elapsed, false)
}

#[cfg(any(test, windows))]
fn overlay_above_game<T: PartialEq>(order: &[T], game: T, overlay: T) -> Option<bool> {
    let game_index = order.iter().position(|window| *window == game)?;
    let overlay_index = order.iter().position(|window| *window == overlay)?;
    Some(overlay_index < game_index)
}

/// How long the route waits for its `requestAnimationFrame` probe. Mirrors
/// `RAF_PROBE_TIMEOUT_MS` in `lib/overlay/overlay-heartbeat.ts`.
const RAF_PROBE_TIMEOUT: Duration = Duration::from_secs(2);

/// No heartbeat for this long, from a window that should be visible, is a
/// fault. The route sends one every 10 s.
const HEARTBEAT_STALE: Duration = Duration::from_secs(25);

/// At most one rebuild per window in this period: a rebuild takes the
/// overlay away for its destroy/create, so a cause it does not cure must not
/// flicker the overlay every check.
const REBUILD_COOLDOWN: Duration = Duration::from_secs(10 * 60);

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum Trigger {
    NotVisible,
    NotTopmost,
    BelowGame,
    RafStalled,
    HeartbeatMissing,
}

impl Trigger {
    #[cfg_attr(not(windows), allow(dead_code))]
    fn as_str(self) -> &'static str {
        match self {
            Trigger::NotVisible => "not visible",
            Trigger::NotTopmost => "not topmost",
            Trigger::BelowGame => "below the game",
            Trigger::RafStalled => "animation frame stalled",
            Trigger::HeartbeatMissing => "heartbeat missing",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct Readback {
    /// `IsWindowVisible` and not DWM-cloaked.
    pub visible: bool,
    pub topmost: bool,
    pub above_game: Option<bool>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct Heartbeat {
    pub received: Instant,
    pub raf_ok: bool,
    /// Milliseconds since the route's last successful `get_ssot`; `None`
    /// before the first one. Reported in heal lines, never a trigger.
    pub ssot_age_ms: Option<u64>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum HealAction {
    Reassert(Trigger),
    Rebuild(Trigger),
    /// The fault survived its re-assert inside the cooldown. Reported once.
    RebuildSuppressed(Trigger),
    /// Readback confirms recovery for this trigger.
    Recovered(Trigger),
}

#[derive(Debug, Default, Clone)]
pub(crate) struct HealState {
    visible_since: Option<Instant>,
    reasserted: Option<(Instant, Trigger)>,
    last_rebuild: Option<Instant>,
    suppression_reported: bool,
}

enum Verdict {
    Healthy,
    Fault(Trigger),
    Undecided,
}

/// One window's action for one check.
///
/// `should_be_visible` is the held game focus with the window out of config
/// mode; `readback` is `None` when no window has the label.
pub(crate) fn decide(
    state: &mut HealState,
    now: Instant,
    should_be_visible: bool,
    readback: Option<Readback>,
    heartbeat: Option<Heartbeat>,
) -> Option<HealAction> {
    let Some(readback) = readback.filter(|_| should_be_visible) else {
        state.visible_since = None;
        state.reasserted = None;
        state.suppression_reported = false;
        return None;
    };
    let pending = state.reasserted.map(|(_, trigger)| trigger);
    let verdict = if !readback.visible {
        state.visible_since = None;
        Verdict::Fault(Trigger::NotVisible)
    } else {
        let since = *state.visible_since.get_or_insert(now);
        if readback.above_game == Some(false) {
            Verdict::Fault(Trigger::BelowGame)
        } else if !readback.topmost {
            Verdict::Fault(Trigger::NotTopmost)
        } else {
            let origin = state.reasserted.map_or(since, |(at, _)| at.max(since));
            let judged_from = origin + RAF_PROBE_TIMEOUT;
            match heartbeat.filter(|h| h.received >= judged_from) {
                Some(h) if now.saturating_duration_since(h.received) <= HEARTBEAT_STALE => {
                    if h.raf_ok { Verdict::Healthy } else { Verdict::Fault(Trigger::RafStalled) }
                }
                _ if now.saturating_duration_since(judged_from) >= HEARTBEAT_STALE => {
                    Verdict::Fault(Trigger::HeartbeatMissing)
                }
                _ => Verdict::Undecided,
            }
        }
    };
    match verdict {
        Verdict::Healthy | Verdict::Undecided if pending == Some(Trigger::BelowGame) => {
            if readback.above_game != Some(true) {
                return None;
            }
            if let Some((at, _)) = state.reasserted.take() {
                // Keep rejecting probes started before the raise.
                state.visible_since = Some(state.visible_since.map_or(at, |since| since.max(at)));
            }
            state.suppression_reported = false;
            Some(HealAction::Recovered(Trigger::BelowGame))
        }
        Verdict::Undecided => None,
        Verdict::Healthy => {
            state.suppression_reported = false;
            state.reasserted.take().map(|(_, trigger)| HealAction::Recovered(trigger))
        }
        Verdict::Fault(trigger) => {
            let changed_order_fault =
                (pending == Some(Trigger::BelowGame)) != (trigger == Trigger::BelowGame);
            if pending.is_none() || changed_order_fault {
                state.reasserted = Some((now, trigger));
                state.suppression_reported = false;
                return Some(HealAction::Reassert(trigger));
            }
            let cooled = state
                .last_rebuild
                .is_none_or(|last| now.saturating_duration_since(last) >= REBUILD_COOLDOWN);
            if cooled {
                state.last_rebuild = Some(now);
                state.reasserted = None;
                state.visible_since = None;
                state.suppression_reported = false;
                return Some(HealAction::Rebuild(trigger));
            }
            if state.suppression_reported {
                return None;
            }
            state.suppression_reported = true;
            Some(HealAction::RebuildSuppressed(trigger))
        }
    }
}

static HEARTBEATS: Mutex<Option<HashMap<String, Heartbeat>>> = Mutex::new(None);

#[cfg_attr(not(windows), allow(dead_code))]
fn latest_heartbeat(label: &str) -> Option<Heartbeat> {
    HEARTBEATS.lock().unwrap_or_else(|e| e.into_inner()).as_ref()?.get(label).copied()
}

/// An overlay route's heartbeat: whether its `requestAnimationFrame` probe
/// fired and how old its last successful `get_ssot` is.
#[tauri::command]
pub(crate) fn overlay_heartbeat(window: tauri::WebviewWindow, raf_ok: bool, ssot_age_ms: Option<u64>) {
    let label = window.label();
    if !crate::focus::FOCUS_GATED_OVERLAYS.contains(&label) {
        return;
    }
    let beat = Heartbeat { received: Instant::now(), raf_ok, ssot_age_ms };
    HEARTBEATS
        .lock()
        .unwrap_or_else(|e| e.into_inner())
        .get_or_insert_with(HashMap::new)
        .insert(label.to_string(), beat);
}

/// Payload of the `overlay-rebuild` event the main window's layout handles.
#[cfg_attr(not(windows), allow(dead_code))]
#[derive(Clone, serde::Serialize)]
struct RebuildRequest<'a> {
    label: &'a str,
    trigger: &'static str,
}

#[cfg(windows)]
fn describe(readback: Option<Readback>) -> String {
    let Some(readback) = readback else {
        return "readback unavailable above_game=unknown".to_string();
    };
    let above_game = match readback.above_game {
        Some(true) => "true",
        Some(false) => "false",
        None => "unknown",
    };
    format!("visible={} topmost={} above_game={above_game}", readback.visible, readback.topmost)
}

/// One line for a focus transition, read back a tick after the poller asked:
/// Tauri's show/hide from this thread is queued to the event loop.
#[cfg(windows)]
fn log_transition(
    app: &tauri::AppHandle,
    focused: bool,
    readbacks: impl Iterator<Item = (&'static str, Option<Readback>)>,
) {
    let parts: Vec<_> = readbacks
        .map(|(label, readback)| format!("{label}({})", describe(readback)))
        .collect();
    let event = if focused { "game focused" } else { "game left" };
    crate::app_log(app, format!("overlay focus: {event} — {}", parts.join(", ")));
}

/// Run one health check over every focus-gated overlay window.
#[cfg(windows)]
pub(crate) fn check(
    app: &tauri::AppHandle,
    game_focused: bool,
    transition: Option<bool>,
    states: &mut HashMap<&'static str, HealState>,
) {
    use tauri::{Emitter, Manager};
    let order = platform::game_order();
    let readbacks: Vec<_> = crate::focus::FOCUS_GATED_OVERLAYS
        .iter()
        .map(|&label| {
            let win = app.get_webview_window(label);
            let readback = win.as_ref().and_then(|win| platform::read_back(win, order.as_ref()));
            (label, win, readback)
        })
        .collect();
    if let Some(focused) = transition {
        log_transition(app, focused, readbacks.iter().map(|(label, _, readback)| (*label, *readback)));
    }

    let now = Instant::now();
    for (label, win, readback) in readbacks {
        let should_be_visible = game_focused && !crate::overlay_hook::config_mode(label);
        let heartbeat = latest_heartbeat(label);
        let state = states.entry(label).or_default();
        let Some(action) = decide(state, now, should_be_visible, readback, heartbeat) else {
            continue;
        };
        let seen = format!(
            "{}; heartbeat {}",
            describe(readback),
            match heartbeat {
                Some(h) => format!(
                    "{} s ago, raf_ok={}, ssot ok {}",
                    now.saturating_duration_since(h.received).as_secs(),
                    h.raf_ok,
                    h.ssot_age_ms.map_or("never".to_string(), |ms| format!("{} s ago", ms / 1000)),
                ),
                None => "never received".to_string(),
            }
        );
        match action {
            HealAction::Reassert(trigger) => {
                let repair = if trigger == Trigger::BelowGame {
                    "re-asserting topmost"
                } else {
                    "re-showing and re-asserting topmost"
                };
                crate::app_log(app, format!(
                    "overlay heal: {label} {} ({seen}) — {repair}",
                    trigger.as_str()
                ));
                if let Some(win) = &win {
                    if trigger != Trigger::BelowGame {
                        if let Err(e) = win.show() {
                            crate::app_log(app, format!("overlay heal: {label} show failed: {e} ({seen})"));
                        }
                    }
                    if let Err(e) = platform::reassert_topmost(win) {
                        crate::app_log(app, format!("overlay heal: {label} topmost failed: {e} ({seen})"));
                    }
                }
            }
            HealAction::Rebuild(trigger) => {
                crate::app_log(app, format!(
                    "overlay heal: {label} follow-up found {} ({seen}) — asking the main window to rebuild it",
                    trigger.as_str()
                ));
                if let Some(map) = HEARTBEATS.lock().unwrap_or_else(|e| e.into_inner()).as_mut() {
                    map.remove(label);
                }
                let request = RebuildRequest { label, trigger: trigger.as_str() };
                if let Err(e) = app.emit_to("main", "overlay-rebuild", request) {
                    crate::app_log(app, format!("overlay heal: {label} rebuild request failed: {e} ({seen})"));
                }
            }
            HealAction::RebuildSuppressed(trigger) => {
                crate::app_log(app, format!(
                    "overlay heal: {label} follow-up found {} ({seen}) — rebuild suppressed after an attempt within the last {} min",
                    trigger.as_str(),
                    REBUILD_COOLDOWN.as_secs() / 60
                ));
            }
            HealAction::Recovered(trigger) => {
                crate::app_log(app, format!(
                    "overlay heal: {label} recovered from {} after re-assert ({seen})",
                    trigger.as_str()
                ));
            }
        }
    }
}

#[cfg(windows)]
mod platform {
    use super::{overlay_above_game, Readback};
    use windows::core::w;
    use windows::Win32::Foundation::{BOOL, HWND, LPARAM};
    use windows::Win32::Graphics::Dwm::{DwmGetWindowAttribute, DWMWA_CLOAKED};
    use windows::Win32::UI::WindowsAndMessaging::{
        EnumWindows, FindWindowW, GetWindowLongW, IsWindowVisible, SetWindowPos, GWL_EXSTYLE,
        HWND_TOPMOST, SWP_ASYNCWINDOWPOS, SWP_NOACTIVATE, SWP_NOMOVE, SWP_NOSIZE, WS_EX_TOPMOST,
    };

    fn hwnd_of(win: &tauri::WebviewWindow) -> Option<HWND> {
        win.hwnd().ok().map(|h| HWND(h.0 as *mut _))
    }

    pub(super) fn game_order() -> Option<(HWND, Vec<HWND>)> {
        unsafe extern "system" fn collect_window(hwnd: HWND, data: LPARAM) -> BOOL {
            // EnumWindows calls back synchronously with the live vector below.
            unsafe { &mut *(data.0 as *mut Vec<HWND>) }.push(hwnd);
            BOOL(1)
        }

        let game = unsafe { FindWindowW(w!("POEWindowClass"), None) }.ok()?;
        let mut order = Vec::new();
        unsafe {
            EnumWindows(Some(collect_window), LPARAM(&mut order as *mut Vec<HWND> as isize))
        }
        .ok()?;
        Some((game, order))
    }

    pub(super) fn read_back(
        win: &tauri::WebviewWindow,
        order: Option<&(HWND, Vec<HWND>)>,
    ) -> Option<Readback> {
        let hwnd = hwnd_of(win)?;
        unsafe {
            let mut cloaked: u32 = 0;
            let cloaked = DwmGetWindowAttribute(
                hwnd,
                DWMWA_CLOAKED,
                &mut cloaked as *mut u32 as *mut _,
                std::mem::size_of::<u32>() as u32,
            )
            .is_ok()
                && cloaked != 0;
            let topmost = GetWindowLongW(hwnd, GWL_EXSTYLE) & WS_EX_TOPMOST.0 as i32 != 0;
            Some(Readback {
                visible: IsWindowVisible(hwnd).as_bool() && !cloaked,
                topmost,
                above_game: order.and_then(|(game, order)| overlay_above_game(order, *game, hwnd)),
            })
        }
    }

    /// Asynchronous so a hung window thread cannot stall the focus poller.
    pub(super) fn reassert_topmost(win: &tauri::WebviewWindow) -> Result<(), String> {
        let hwnd = hwnd_of(win).ok_or("HWND lookup failed")?;
        unsafe {
            SetWindowPos(
                hwnd,
                HWND_TOPMOST,
                0,
                0,
                0,
                0,
                SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE | SWP_ASYNCWINDOWPOS,
            )
            .map_err(|e| e.to_string())
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SHOWN: Readback = Readback { visible: true, topmost: true, above_game: None };
    const BELOW: Readback = Readback { above_game: Some(false), ..SHOWN };

    fn beat(received: Instant, raf_ok: bool) -> Option<Heartbeat> {
        Some(Heartbeat { received, raf_ok, ssot_age_ms: Some(1_000) })
    }

    fn secs(n: u64) -> Duration {
        Duration::from_secs(n)
    }

    mod keep_regression {
        use super::*;

        #[test]
        fn topmost_overlay_below_game_requires_its_own_raise_before_rebuild() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            assert_eq!(
                decide(&mut state, t0, true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(5), true, Some(BELOW), None),
                Some(HealAction::Rebuild(Trigger::BelowGame))
            );

            let mut state = HealState::default();
            let above = Readback { above_game: Some(true), ..SHOWN };
            assert_eq!(
                decide(&mut state, t0, true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(5), true, Some(above), None),
                Some(HealAction::Recovered(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(10), true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
        }
    }

    mod keep_critical {
        use super::*;

        /// Silent: missing order evidence can falsely settle a repair or let
        /// another fault escalate before its own repair has run.
        #[test]
        fn unknown_order_does_not_confirm_or_escalate_an_order_repair() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            assert_eq!(decide(&mut state, t0, true, Some(SHOWN), None), None);
            assert_eq!(
                decide(&mut state, t0 + secs(5), true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(10), true, Some(SHOWN), beat(t0 + secs(9), true)),
                None
            );
            assert_eq!(
                decide(&mut state, t0 + secs(15), true, Some(BELOW), None),
                Some(HealAction::Rebuild(Trigger::BelowGame))
            );

            let mut state = HealState::default();
            let hidden = Readback { visible: false, ..SHOWN };
            assert_eq!(
                decide(&mut state, t0, true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(5), true, Some(hidden), None),
                Some(HealAction::Reassert(Trigger::NotVisible))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(10), true, Some(BELOW), None),
                Some(HealAction::Reassert(Trigger::BelowGame))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(15), true, Some(BELOW), None),
                Some(HealAction::Rebuild(Trigger::BelowGame))
            );
        }

        /// Rebuilding in config mode can discard an unsaved arrangement.
        #[test]
        fn ineligible_overlay_below_game_is_left_alone() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            assert_eq!(decide(&mut state, t0, false, Some(BELOW), None), None);
            assert_eq!(decide(&mut state, t0 + secs(5), false, Some(BELOW), None), None);
        }

        /// Silent: a reversed order or an absent handle can authorize an incorrect repair.
        #[test]
        fn overlay_order_requires_both_windows_in_the_top_to_bottom_sample() {
            const GAME: u32 = 1;
            const OVERLAY: u32 = 2;
            for (order, expected) in [
                (&[OVERLAY, GAME][..], Some(true)),
                (&[GAME, OVERLAY][..], Some(false)),
                (&[GAME][..], None),
                (&[OVERLAY][..], None),
            ] {
                assert_eq!(overlay_above_game(order, GAME, OVERLAY), expected, "order {order:?}");
            }
        }

        /// Silent: an early or duplicate check can escalate before the queued repair lands.
        #[test]
        fn delayed_focus_gain_check_restarts_the_periodic_interval() {
            let (ticks, check) = health_cadence(4, true, false);
            assert!(!check, "a due check must wait for the focus show");
            let (mut ticks, check) = health_cadence(ticks, false, true);
            assert!(check, "the delayed gain consumes the due check");

            for elapsed in 1..=5 {
                let (next_ticks, check) = health_cadence(ticks, false, false);
                assert_eq!(check, elapsed == 5, "tick {elapsed} after the shared check");
                ticks = next_ticks;
            }

            let (ticks, check) = health_cadence(0, true, false);
            assert!(!check, "a gain does not check before the show");
            let (_, check) = health_cadence(ticks, false, true);
            assert!(check, "the delayed gain also checks ahead of the periodic deadline");
        }

        /// Silent: the 2026-11-29 lab overlays stayed blank with nothing
        /// logged. A window whose probe fires needs nothing; once the probe
        /// stops firing it is re-asserted first, then rebuilt at the next check.
        #[test]
        fn a_stalled_probe_is_reasserted_then_rebuilt() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            assert_eq!(decide(&mut state, t0, true, Some(SHOWN), None), None);
            assert_eq!(decide(&mut state, t0 + secs(25), true, Some(SHOWN), beat(t0 + secs(23), true)), None);
            let t1 = t0 + secs(30);
            assert_eq!(
                decide(&mut state, t1, true, Some(SHOWN), beat(t0 + secs(28), false)),
                Some(HealAction::Reassert(Trigger::RafStalled))
            );
            // A probe that started before the re-assert does not judge it.
            assert_eq!(decide(&mut state, t1 + secs(5), true, Some(SHOWN), beat(t0 + secs(28), false)), None);
            assert_eq!(
                decide(&mut state, t1 + secs(15), true, Some(SHOWN), beat(t1 + secs(12), false)),
                Some(HealAction::Rebuild(Trigger::RafStalled))
            );
        }

        /// A re-assert that cures it is reported as such, so the log names the
        /// candidate (z-order or a hidden window) and no rebuild follows.
        #[test]
        fn a_window_that_lost_topmost_recovers_after_its_reassert() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            let lost = Readback { visible: true, topmost: false, above_game: None };
            assert_eq!(
                decide(&mut state, t0, true, Some(lost), None),
                Some(HealAction::Reassert(Trigger::NotTopmost))
            );
            assert_eq!(
                decide(&mut state, t0 + secs(15), true, Some(SHOWN), beat(t0 + secs(12), true)),
                Some(HealAction::Recovered(Trigger::NotTopmost))
            );
        }

        /// Silent and wrong: a hidden window may run no frames, so a game out
        /// of focus must not count against it.
        #[test]
        fn no_action_while_the_game_is_unfocused() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            let hidden = Readback { visible: false, topmost: true, above_game: None };
            assert_eq!(decide(&mut state, t0, false, Some(hidden), beat(t0, false)), None);
            assert_eq!(decide(&mut state, t0 + secs(60), false, Some(SHOWN), beat(t0 + secs(59), false)), None);
        }

        /// A probe that started before the window was seen visible again ran
        /// while it may have been hidden, so it does not judge the window.
        #[test]
        fn a_probe_from_before_the_window_was_seen_visible_is_ignored() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            decide(&mut state, t0, false, Some(SHOWN), None);
            assert_eq!(decide(&mut state, t0 + secs(10), true, Some(SHOWN), beat(t0 + secs(9), false)), None);
            assert_eq!(decide(&mut state, t0 + secs(20), true, Some(SHOWN), beat(t0 + secs(9), false)), None);
        }

        /// A route that stops sending heartbeats while it should be up is a
        /// fault once the stale bound passes; before that it is undecided.
        #[test]
        fn a_missing_heartbeat_is_a_fault_only_after_the_stale_bound() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            assert_eq!(decide(&mut state, t0, true, Some(SHOWN), None), None);
            assert_eq!(decide(&mut state, t0 + secs(26), true, Some(SHOWN), None), None);
            assert_eq!(
                decide(&mut state, t0 + secs(27), true, Some(SHOWN), None),
                Some(HealAction::Reassert(Trigger::HeartbeatMissing))
            );
        }

        /// A rebuild takes the overlay away for its destroy/create; a fault it
        /// does not cure must not rebuild it again within the cooldown, and
        /// says so once.
        #[test]
        fn rebuilds_are_rate_limited_per_window() {
            let t0 = Instant::now();
            let mut state = HealState::default();
            let hidden = Readback { visible: false, topmost: true, above_game: None };
            let mut actions = Vec::new();
            for i in 0..8 {
                actions.push(decide(&mut state, t0 + secs(5 * i), true, Some(hidden), None));
            }
            assert_eq!(
                actions,
                vec![
                    Some(HealAction::Reassert(Trigger::NotVisible)),
                    Some(HealAction::Rebuild(Trigger::NotVisible)),
                    Some(HealAction::Reassert(Trigger::NotVisible)),
                    Some(HealAction::RebuildSuppressed(Trigger::NotVisible)),
                    None,
                    None,
                    None,
                    None,
                ]
            );
            let later = t0 + REBUILD_COOLDOWN + secs(10);
            assert_eq!(
                decide(&mut state, later, true, Some(hidden), None),
                Some(HealAction::Rebuild(Trigger::NotVisible))
            );
        }
    }
}
