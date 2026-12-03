# Tauri v2 Overlay Guide

> **Status: Current implementation guide.** Last verified against desktop code:
> 2026-09-07. Runtime observations that are valuable but not statically provable
> are labelled as such. Earlier debugging detail is preserved in
> [the historical overlay notes](history/overlay-debugging-notes.md).

Read `desktop/src/lib/README.md` for desktop components, stores, navigation, and
OCR lifecycle. The proposed Rust-owned navigation contract is specified in
tracker item `POE-88` (LabCompass fidelity restoration and overlay SSOT).

Switchable background modules are a separate mechanism with its own recipe: see
the module doc of `desktop/src-tauri/src/modules.rs`. The three overlay `enabled`
flags and `lab_overlays_enabled` documented here are NOT modules.

## Non-negotiable regression guards

1. **Capabilities:** every overlay label must appear in
   `desktop/src-tauri/capabilities/default.json`. Missing labels make Tauri APIs
   unavailable to that window. The bare `overlay` label in that list is a legacy
   entry: nothing builds a window under it (checked 2026-09-12). The global
   read prompt window `prompt` (POE-388) and OCR region editor window
   `overlay-region-editor` (POE-411) are listed there too.
2. **Physical persistence:** `outerPosition()` and `outerSize()` produce physical
   coordinates. Widget placements persist physical, window-relative geometry;
   OCR previews apply exact `PhysicalPosition`/`PhysicalSize` after construction.
3. **Logical construction:** `WebviewWindow` constructor dimensions are logical.
   Convert persisted physical width/height with Tauri `scaleFactor()` for initial
   construction, then apply exact `PhysicalPosition`/`PhysicalSize` in
   `tauri://created`. Do not use `window.devicePixelRatio` for overlay geometry.
4. **Label reuse is asynchronous:** Tauri frees a window label asynchronously,
   and recreating one too soon has produced "already exists" failures. A driver
   that destroys and rebuilds a window must serialise the two and retry with
   backoff (`module-lifecycle.ts`'s `MAX_CREATE_ATTEMPTS`,
   `widget-window.ts`'s close/destroy rounds).
5. **Settings survival:** legacy overlay settings are not rebuilt from `AppState`.
   `persist_overlay_settings` must copy every persisted overlay field, and
   `test_overlay_settings_survive_persist_cycle` must cover additions. WIDGET
   placements are the exception and must stay out of that function:
   `Settings.widgets` IS owned by an `AppState` mutex, so it travels through
   `from_state`, and carrying the file's copy forward would undo the write
   `set_widget_geometry` just made. `settings/mod.rs` has a test that fails if it is
   ever added there. The read prompt's `prompt.read` placement is such a
   widget row; its window has no persisted field of its own.
6. **Error visibility:** log failed invoke, window, and event operations. Do not
   silently swallow failures in overlay paths.

## Screen reading (GGG policy)

This section is the single normative statement of when the desktop app may read
the screen. Other documents link here instead of restating it.

GGG's third-party policy ([developer docs](https://www.pathofexile.com/developer/docs),
fetched 2026-11-13): *"Reading from the screen or clipboard may only be performed
once per manual key press"*, and an app that reads the screen, the clipboard or
logs must keep the user aware of what the data is used for.

- **One accepted read, one frame (current, POE-409).** The global read hotkey
  (`read_hotkey.rs`) captures a frame even with no Client.txt arm, while the game
  is foreground and capture privacy consent permits it. Dismissal polling runs
  first; all same-tick exact-generation hide acknowledgements must succeed
  before the configured delay and capture. A failed hide handshake drops the
  read with zero captures. Privacy refusal and capture failure produce no
  no-match result and never retry.
- **First matching reader.** Eligible readers probe that saved frame, with the
  most recent Client.txt mechanic first, followed by the remaining readers.
  An armed font-options reader is tried first; unarmed font options have no
  route. The gem probe's match rule is in
  [Reader ownership](LAB-FONT-OCR-LIFECYCLE.md#reader-ownership); there is no
  CRAFT probe. Only the first match consumes the saved frame; losing
  probes publish nothing. Module switches and lifecycle identities still gate
  selected work. Screen matches and read completion never update log recency.
  Each probe compares only its banked region, and a miss moves to the next
  reader. A press whose probes all miss offers recalibration instead of
  sweeping: the read prompt shows “No mechanics detected” above “Press <key>
  within N s to recalibrate” (`ReadHotkeySettings.recalibrate_seconds`, default 5;
  Rust clears it when the window ends, with no sweep and no grab). Only a press
  inside that window whose own probes also miss may let a reader with an
  uncalibrated region run its recalibration sweep, on that press's one frame,
  once per screen setup ([ADR-035](adr/035-a-read-key-press-sweeps-only-after-every-banked-probe-missed-once-per-screen-setup.md)
  and its POE-459 amendment); meanwhile the read prompt shows “No mechanics detected”
  above “Running a recalibration sweep…” with a spinner. `app.log` gets one
  `Read key: <reader> probe — no match` line per miss, a
  `Read key: no mechanics found — running a recalibration sweep now` line when
  the sweep starts, and one
  `Read key: <result> in N ms (grab, calibration, probes)` line per press, where
  `calibration` is the sweep's time (0 when none ran),
  except a suppressed one (its hide handshake timed out or the capture gate
  refused the grab), which writes none.
  `read_hotkey::dispatch_press` is the home of this order and these lines.
- **No match.** A successfully captured frame that matches no reader publishes
  “Nothing detected after recalibrating” above “Check Settings → OCR Regions →
  Preview”. Rust ends the no-match recalibration window; the global dismiss key
  can hide it sooner. The next completed result replaces it. Each
  result has a fresh presentation identity, so unchanged polls cannot restore
  dismissed content. Superseded completions cannot overwrite newer results or
  Client.txt arms. Ordinary detected notices show “Mercenary detected” above
  “Press <key> to read”, with their existing native presentation expiry.
- **No automatic capture.** No capture is triggered by Client.txt events,
  timers, loops, retries, cursor hover or panel polling. A fixed delay between
  the press and the grab is allowed; polling until a panel appears is not.
- **Client.txt stays automatic.** Log reading may arm readers and show the
  Mercenary "press <key> to read" prompt (POE-388); it never triggers a capture.
- **Manual one-shot buttons are allowed.** Recalibrate and debug capture take
  one grab per click.
- **Boss-loot capture key.** Its own key is a manual one-shot of the area near
  the mouse, one press = one grab, and stays allowed (Operator ruling
  2026-11-13).
- **No clipboard, no input.** The app reads no clipboard and sends no input to
  the game.

## Dismissal

**Current implementation, verified against code 2026-11-16 (POE-398).**
Temporary widgets retain their existing Client.txt/context-end signals and own
lifecycle. Registry-enabled widgets also hide on a timeout or an observed
shortcut, whichever applies first. The static applicability owner is
[`WidgetSpec.dismiss` in widget-registry.ts](../desktop/src/lib/overlay/widgets/widget-registry.ts);
this table describes that registry and the existing lifecycle owners:

| Widget | Existing lifecycle | Timeout + shortcut |
|---|---|---|
| `temple.offers` | Temple context/advice end | Both |
| `mercenary.verdict` | Mercenary context and existing linger | Both |
| `lab.fontalerts` | Font round/context reset and read result | Both |
| `temple.door` | Temple advice end/area change | Neither |
| `lab.comparator` | Client.txt gem clear/area change | Neither |
| `lab.compass`, `lab.pathstrip`, `lab.timer` | Lab context | Neither |
| `loot.confirmation`, `loot.capture` | Loot capture/confirmation lifecycle | Neither |
| `prompt.read` read slot | Read result or prompt context end | No-match key only; native expiry |
| `prompt.read` layout slot | Layout load, LabExited or lab-session teardown | Both; global values |

**Current missing-layout notices (POE-483, 2026-11-25).** The lab window's
`createLabSession` owns the selected-difficulty 404 snapshot and identity;
network/server failures and an unavailable server URL never mean missing layout.
Eternal maps to the Planner value Uber. The session publishes `lab-layout-notice`
and answers `lab-layout-notice-request`; the prompt subscribes before requesting
catch-up and accepts only newer revisions. Replayed snapshots preserve identity,
so they cannot restore dismissed content. Generation/request fences prevent stale
fetches from restoring or clearing a newer notice, including after lab exit.

The one `prompt.read` placement holds a top-aligned stack: missing-layout notice
first, read notice second, with a 4px gap only while both exist. N1 uses the
global timeout and shortcut, with no per-widget override; read-slot lifetimes
remain native-owned. One dismiss-key press hides both eligible slots through one
`ack: false` host. A timeout removes only its own slot and space. A new read
sequence restores only the read slot; a different missing difficulty gives N1 a
fresh identity. The prompt holds only the received replica and view dismissal
state; it never fetches a layout or derives missing state from navigation.

Settings → Game Integration places **Overlay dismissal** beside **Read screen**.
Global timeout options are Off, 5, 10, 20 and 30 seconds; the Rust default is
10 seconds. The global shortcut defaults to Esc. Each applicable widget has
independent timeout and shortcut inheritance or override controls. Inherited
controls display the current global value. Esc is bindable; **Cancel** ends
listening without saving and **Reset to Esc** restores the global binding.
Settings remain unknown/disabled until SSOT loads. Saves use
`overlay_dismiss_set_settings`, then fetch the accepted SSOT echo; refusals show
the native error and retain the saved values. The transient SSOT `pending` list
is never persisted by this editor.

`createDismissal` in `widget-dismissal.svelte.ts` hides view content without
writing reader/module state. A show edge or changed content identity restores
the widget and starts its timeout; repeated polls of the same read do neither.
Off is zero. Timeout changes resolve from the original show/read time.
Shortcuts are observed by the native sampler only while the game is foreground;
they are never swallowed or sent to the game.

For a press that both dismisses and reads, `read_hotkey.rs` queues dismissal
before the read delay and capture. `createDismissalHost` registers Temple and
Lab through `overlay_dismiss_host(window)`. Mercenary uses `ack: false` because
its window is excluded from captures, so it neither registers nor acknowledges.
The prompt host uses the same `ack: false` path. Its local key-only dismissal
descriptor applies only to no-match content, without a registry flag or Settings row;
the no-match result's lifetime is Rust's recalibration window (POE-459).
Rust retains an ordered, bounded list of `{ gen, shortcut }` in
`overlayDismiss.pending`, also delivered through `overlay-dismiss-key` events.
Hosts union both delivery paths, deduplicate exact generations and process the
available batch in ascending generation order. A late earlier generation still
applies; acknowledging a later generation never acknowledges an earlier one.

The host waits for settings and content readiness, settles Svelte effects,
applies the matching hide, then waits for `tick()` and two animation frames
before `overlay_dismiss_ack(window, gen)`. Content restored during that repaint
is hidden again with two fresh frames before the acknowledgement. In particular,
Lab waits for its alert payload before acknowledging; an unloaded widget cannot
claim it has hidden content it has not received.

Rust waits for every still-existing registered host to acknowledge **every
dismissal generation from the read's sampling tick**, within **one overall
500 ms budget** for that set. A timeout or a generation evicted from the bounded
pending list drops the press without capturing or consuming reader work. A
later acknowledgement cannot revive that read. Debug logs record successful
acknowledgement waits; dropped presses log the missing-hide timeout.

**Residual Windows compositor gap:** Svelte hide plus two animation frames
proves webview progress, not that Windows has presented that surface to the
capture API. The 500 ms bound is an accepted interim, not a measured compositor
guarantee. **C1 runtime smoke remains OPEN** and blocks overall POE-398 Done:

1. Bind read and dismissal to the same key. With debug frame dumps enabled,
   take ten presses with Temple offers visible and another ten with Lab font
   alerts visible. Every dump must omit the respective widget and every press
   must log its Temple/Lab acknowledgement wait.
2. With Esc configured, verify Esc reaches the game (opens its menu) while
   hiding Temple offers; repeat independently for Lab font alerts.
3. With the game in the background, verify Esc hides neither Temple offers nor
   Lab font alerts.

Linux READBACK and Windows cross-compilation do not close this runtime gate.

## Overlay types

EVERY overlay calls `set_overlay_clickthrough(label)`, and that call does two
things: it installs `WS_EX_TRANSPARENT`/`WS_EX_NOACTIVATE` behavior on the
window, and it REGISTERS the window with the shared `WH_MOUSE_LL` hook
(`desktop/src-tauri/src/overlay_hook.rs`). Registration is not about being
interactive — it is what lets the hook repair the `WS_EX_TRANSPARENT` WebView2
strips off when it rebuilds child windows. The hook is installed by the first
window to register and torn down when the last one is destroyed.

Which clicks a window CLAIMS is a separate, per-window declaration made by the
window's own page:

- `set_overlay_hot_rects(label, rects)` — window-relative rectangles in
  PHYSICAL pixels (`getBoundingClientRect()` × the window's Tauri
  `scaleFactor()`; the conversion and the change test are in
  `desktop/src/lib/overlay/hot-rects.ts`). A click inside one is consumed and
  re-emitted to that window as `overlay-click {label, x, y}`; everything else
  reaches the game. Declaring nothing — which is what the Lab compass, Lab map,
  Lab timer and mercenary widget do — makes a window display-only. Listen with
  `getCurrentWebviewWindow().listen('overlay-click', …)`; a bare `listen()` from
  `@tauri-apps/api/event` registers for the `Any` target and a labelled
  `emit_to` does not match it (tauri 2.10.3 `manager/mod.rs:602-628`).
- `set_overlay_has_content(label, has_content)` — a window that is drawing
  nothing claims nothing, whatever it declared.
- `set_overlay_config_mode(label, on)` — while on, the window is genuinely
  interactive (`set_ignore_cursor_events(false)`) and the hook leaves it
  entirely alone: it neither repairs `WS_EX_TRANSPARENT` nor intercepts.

Outside config mode a window's `WS_EX_TRANSPARENT` is never cleared, so a
button appearing and disappearing is a hot rect being declared and withdrawn,
never a transparency flip.

The OCR Region Preview is the display-only `overlay-preview` window opened by
Settings at `/overlay?preview=<key>`. Settings reads `get_ocr_rects`, positions
the frame in capture pixels plus the game-monitor origin, applies the WebView2
transparency nudge, calls `set_overlay_clickthrough`, and owns its 10-second
timer and destruction. The route only renders the query's label and
`[x, y, w, h]`; it declares no hot rects, never enters config mode, and has no
Save, Cancel, drag, or resize controls. Escape is handled by the Settings
window, which destroys the preview. `overlay-preview` is excluded from every
screen grab while the grab is taken, so its frame and label cannot become OCR
input.

The current `overlay-region-editor` window at `/overlay/region-editor` edits
one Manual OCR region at a time; Settings owns it through
`createRegionEditorOwner` in `desktop/src/lib/overlay/ocr-region-editor.ts`.
Its mode and geometry source follow [Screen Geometry — Mode](../desktop/src/lib/README.md#ocr-region-mode).

The Lab comparator widget is the interactive Lab surface: it marks the button
column (and the trade-queue row while that shows) with `[data-hot]`, and the
shared widget host maps forwarded coordinates with `cssHotPoint` and
`elementFromPoint`, then calls `widget-actions.ts`'s `dispatch`. Buttons must be inside a declared rect and expose their
`data-action` metadata; the host claims each marked element rather than a band
measured from a window edge.

The accepted action-dispatch boundary is recorded in
[ADR-029](adr/029-overlay-widget-action-boundary.md).
Current native setup behavior (verified 2026-11-02): a window that disappears
during the click-through setup delay still returns the `window-gone` failure,
but logs at Info; other setup failures log at Error.

The hook pairs button-up with button-down: it consumes a release only when it
consumed the matching press, so a drag that started on the game keeps its
release. Two overlapping windows are resolved by **the most recently shown
one** (POE-239) **(merged, not yet run on Windows — the POE-239 smoke bullet is
the acceptance)**: the hook cannot see z-order, so it uses the two show signals
Rust does receive — the window's registration, and the EDGE from empty to
drawing in `set_overlay_has_content(label, true)` — and the later of the two
wins. Only the false→true edge counts, never a repeat of `true`: the widget
host sends the flag when emptiness flips. The Lab comparator widget has no
per-tick re-assert, so a price tick does not restamp its shown sequence or let it
out-rank a window the user had just opened. Registration order is the tiebreak and one
monotonic counter cannot produce a tie, so it is there only to keep the answer
total. The rule this replaces was first-registered-wins, which handed a shared
click to the window built FIRST, i.e. the one most likely to be underneath.
`set_overlay_hot_rects` logs one line per pair per registration when a window's
rects land on another registered window's, so a click going to the window the
user did not mean is something the log already named. Hot rects are
window-relative. Every declaring window is currently a monitor-sized host on
the game's monitor, so the translation is a no-op today. It stays because the
comparison is only meaningful in screen space: while one declaring window was a
small, user-placed box, comparing the raw window-relative declarations reported
collisions the screen did not have. A pair is skipped, silently and without being marked
reported, while either window's rect is unknown — a page declares its rects
during the ~1 s before its HWND resolves, and the next declaration after it does
name the pair. The command routes the returned lines through `app_log`, not `log::warn!`:
`env_logger` is initialised with no filter and `RUST_LOG` is unset, so anything
below Error never reaches `app.log`.

**Config mode is exclusive by construction, so no z rule applies to it.**
`hit_test` skips a config-mode window because the webview is taking those
clicks natively — the hook has nothing to award, not a lower priority to
assign. Do not invert that skip into "config mode wins": consuming the click
would re-emit it as an `overlay-click`, which is the one thing the window being
arranged is not listening for.

Temple (`temple`) and merc verdict (`mercenary`) are overlays COUPLED TO A
MODULE FLAG rather than to an overlay setting: the module toggle creates and
destroys the window, and `desktop/src/lib/overlay/module-lifecycle.ts` orders
those transitions so a fast off→on→off cannot strand a transparent
always-on-top window. The flag is not quite the whole desired state for a
window with WIDGETS: a live config session is ORed into it so the user can
arrange positions with the module off (the ordering contract below), which is
the one thing that raises such a window without any module work running. The
temple, merc, lab and prompt windows follow the Rust focus poller's
game-focus show/hide behavior, and appear in `set_debug_mode`'s force-show
branch.

The read prompt (`prompt`, POE-388) is the one APP-LEVEL widget window
([ADR-021](adr/021-a-module-draws-one-window-on-the-game-monitor-and-widgets-inside-it.md)
amendment): no module flag governs it, so its `createModuleWindows` row is
always granted and enabled, and its route draws the single `prompt.read`
widget through `createReadPromptPresentation`: the two-slot notice area described
in [Dismissal](#dismissal), including a compact header/body read notice while
`ssot.readPrompt.mechanic` is set, or the no-match result described in
[Screen reading](#screen-reading-ggg-policy). Divine Font (POE-438) and
Incursion (POE-460) arms are kept for read-key routing but not presented, so
the prompt shows detected text for Mercenary only; see
[Temple lifecycle](TEMPLE-LIFECYCLE.md) for Temple arming and advice clearance.
The no-match result still shows for
every read. A Divine Font read that leaves a gem slot uncertain shows a
request to wait for the reveal and press again (`ssot.readPrompt.gemUncertain`,
see [Lab Font OCR lifecycle](LAB-FONT-OCR-LIFECYCLE.md)). It is
display only, and it is in `capture.rs` `EXCLUDED_WHILE_GRABBING`
([ADR-023](adr/023-a-window-excluded-from-the-grab-may-cover-what-its-module-reads.md)
amendment), so it is never in a read frame. The lab widget window is governed by `lab_overlays_enabled`; its compass, map
and timer widgets share one lab nav session owned by the lab window page, while
each keeps its own in-lab visibility rule; the comparator draws on gem results
whether or not the player is in the lab.
Persisted geometry is independent of the
coupling: the merc widget's placement is a `Settings.widgets` row like the
temple's, and neither monitor-sized window has a persisted rect of its own
(below).

The merc widget's **on-screen lifecycle** (owner decision, 2026-09-01) is: shown
for as long as a recruit window is being worked — `scanning` (a press read
running), `live` (reading), `done` (rounds finished; reads on the next press) —
and for `LINGER_MS` (4 s) after the module goes `idle`, whether that idle is
"window gone" over a capture retired by a non-occluded missed press or an area
change, or "waiting" over nothing; then the panel clears
and the whole overlay disappears. The gate is `overlayShown` in
`desktop/src/lib/mercenaries/overlay-view.ts`; the route owns only the clock.
The full contract is in `desktop/src/lib/mercenaries/README.md`.

The merc widget is `resizable: 'width'` (owner decision, 2026-08-25): the host
sizes its height to content, while config mode offers left/right edges only.
The widget's width and position are persisted in `Settings.widgets`; its height
is not a setting and no separate config window locks it. The monitor-sized
window remains the canvas against which the widget is placed.

For the merc widget, click-through is a correctness requirement, not a
preference. The capture loop reads the screen only while the game is the RAW
foreground window (`AppState.game_in_foreground`), while overlay visibility
follows `game_focused`, which is HELD over our own windows. The two reads are
deliberately never unified — so a click that focused the verdict overlay would
drop the raw flag and stop the loop producing the verdict on screen.

**Creation fails loudly if click-through cannot be applied.**
`set_overlay_clickthrough` still spends ~1 s waiting for the WebView2 HWND — it
is not available sooner — but it now AWAITS that work and returns
`Result<(), String>`. Four things can fail it: the label is gone by the time the
wait elapses (`window-gone`), the HWND never becomes available, the belt below
finds the style did not take, or `set_ignore_cursor_events(true)` refuses. The
first three are the live signals; the fourth is close to unreachable, because
tao's Windows implementation returns `Ok` unconditionally and Tauri only errors
when the event loop is already gone — it is kept because "close to unreachable"
is not "cannot happen", and swallowing it is the defect this command was fixed
for. Registration with the hook is still attempted on every path that has an
HWND, because a window the caller decides to keep must stay repairable.

`window-gone` carries a machine-readable prefix, and it is the ONE ordinary
failure: an overlay toggled off inside the 1 s wait looks exactly like this and
has nothing left to catch a click. The caller reports it as an info line rather
than a warning (`$lib/overlay/clickthrough-report.ts`); every other reason means
a live window that may be opaque to the mouse. The literal is pinned at both
ends, in `lib.rs`'s tests and in `clickthrough-report.test.ts`.

The belt is a Rust-side read-back: after applying, the setup asks the window
what `WS_EX_TRANSPARENT` it actually carries (`overlay_hook::is_transparent`)
and fails if it reads back missing. Two things make it a read-back rather than a
race, and both are load-bearing:

- **`window.hwnd()` is the barrier.** `set_ignore_cursor_events` posts its work
  to the event loop and returns; `hwnd()` is a blocking round-trip to that same
  loop, so by the time it answers the style call has been serviced. The belt
  sits after that call for this reason. Moving it earlier, or making the lookup
  non-blocking, breaks the ordering silently.
- **It reads three times, 20 ms apart.** WebView2 is still building children
  underneath, and child-building is what strips `WS_EX_TRANSPARENT` in the first
  place, so a verdict that destroys the user's overlay must not rest on one
  sample. The passing path costs one read; only the failing path pays 40 ms.

An unreadable style is UNKNOWN, not missing — `GetWindowLongW` answers 0 both
for "no extended styles" and for an error, the same rule the hook's own repair
uses — so a Win32 hiccup does not tear a working overlay down.

The 500 ms `set_noactivate` re-apply stays fire-and-forget on its own thread: it
is a repair of a style WebView2 may strip while it builds children, not a gate.
It resolves the LABEL again rather than reusing the handle it was given, because
callers now answer a failure by DESTROYING the window and Win32 recycles HWND
values — a raw handle half a second old can name someone else's window. A
destroyed overlay leaves the hook's registry through the `Destroyed` arm of
`on_window_event`, which also tears the hook down when it was the last one.

What the caller does with the failure differs by overlay type. The two answers
are in the windows `lib/overlay/module-windows.svelte.ts` builds (the layout
supplies the rows):

- The two MODULE-COUPLED windows (temple, merc) destroy the half-built window
  and report the creation failed, which `module-lifecycle.ts` retries with its
  bounded budget. Half-built is worse than absent here — both windows are the
  size of the game monitor, so one that never became click-through swallows
  every click on the screen, and a click on the merc window also takes focus,
  drops `game_in_foreground` and stops the capture loop.
- The `lab` window is a monitor-sized widget host governed by
  `lab_overlays_enabled`; its creation awaits click-through and destroys a
  half-built window on failure, like the temple window.

The window is still INTERACTIVE for that ~1 s, which no amount of reporting
closes: `focus: false` on the constructor stops the window activating itself,
but a click landing in it during that second still hits the panel. What changed
is that a setup which never completed is no longer indistinguishable from one
that did.

## Widget overlays

A module may instead open ONE fullscreen, click-through window over the game's
monitor and place small panels — WIDGETS — inside it. The temple and mercenary
are module-coupled widget windows (POE-225, POE-232); the `lab` window now hosts
the timer, compass, path-strip and comparator widgets.

- **What owns each window, and what a widget's own switch does.** The temple's
  and the merc's windows follow their MODULE flag; the `lab` window follows the
  `lab_overlays_enabled` setting (POE-231) — no module, no capture loop, no
  feature grant. Both kinds OR in a live widget-config session, so Settings can
  arrange widgets with the module or the switch off. The switch governs the
  WINDOW only: each widget keeps its own `visible` flag. That is a CHANGE from
  the four per-window lab overlays it replaced, where flipping the category
  force-flipped all four. One consequence to know: the sidebar's per-widget rows
  read `lab_overlays_enabled && visible`, so a click while the switch is off
  writes the widget's flag with nothing on screen to show it — gating those rows
  on the switch is the open alternative (owner's call, 2026-09-12). Two shipped
  defaults also coincide, `lab.comparator` and `lab.compass` both starting at
  (100, 100), so a fresh profile draws them stacked until one is dragged.

- The window is the GAME monitor (POE-237). Each window
  `lib/overlay/module-windows.svelte.ts` builds (rows from the layout) asks
  Rust's `get_game_monitor` — which the focus poller answers from the PoE
  window's own HWND — and matches it against an `availableMonitors()` entry by
  POSITION, because the two enumerations do not share an id space; the rule is
  `overlay/monitor-choice.ts` and it falls back to `primaryMonitor()` (then
  `currentMonitor()`) on every failing path, which is what shipped before
  POE-237. It constructs at the monitor's logical size and applies the exact
  `PhysicalPosition`/`PhysicalSize` in `tauri://created` — guard 3, with that
  monitor's own scale factor. It has no persisted rect and is not resizable: the
  window IS the canvas every widget's persisted coordinate is measured against,
  so resizing it to content would invalidate every placement inside it. Each
  widget sizes itself in CSS instead. When the game moves to another display
  Rust emits `game-monitor-changed` to the main window and the
  layout REBUILDS the window there through the driver's own off/on **(merged, not
  yet run on Windows — smoke item 10 is the acceptance)** — a different display
  is a different canvas: different size, different scale factor,
  different coordinate space for every widget in it. Two cases do NOT rebuild.
  A notice naming the display the window was already BUILT on only teaches it
  the id, so the layout records the id and stops. The recorded id is the display
  the window WENT ON, not the one Rust named: a build that fell back to the
  primary — nothing had seen the game window yet, or the webview could not list
  the display Rust named — records `0`, because recording the game's id there
  would make the next notice's id guard return early and strand the overlay on
  the wrong screen. And a live widget-config session
  DEFERS the rebuild to its end: a rebuild is a destroy, and that window is the
  surface the user is dragging widgets on — taking it down mid-session drops
  them into a window that no longer exists and leaves Settings on
  `Configuring…` waiting on a destroyed host. The deferral leaves the recorded
  display untouched, so the next notice still rebuilds; and when the session was
  the only thing holding the window up, its end tears the window down and the
  next build asks `get_game_monitor` afresh.
  **The question is asked a SECOND time, once the build has settled** (POE-245,
  `widget-window.ts`'s `reconcileMonitor` over `monitor-choice.ts`'s `gameMonitorAfterBuild`
  and `builtOnStaleMonitor`). The first ask happens before the constructor and
  the answer can move while the window is still being built —
  `set_overlay_clickthrough` alone spends ~1 s waiting for the WebView2 HWND.
  Rust does emit a `game-monitor-changed` for that move, but the notice handler
  cannot act on one that arrives before the driver has settled the create
  (`built()` is false, there is no window to rebuild), and
  `remember_game_monitor` emits only on a CHANGE — so that notice is the only
  one there will ever be. It is therefore RECORDED rather than dropped, and the
  reconcile consumes it. Three details are load-bearing. The corner it compares
  against is a LOCAL captured where the build assigns it, not the module
  variable, because the notice handler writes that variable in between — reading
  it back is how the first version of this fix defeated itself. The reconcile
  runs on a `setTimeout(…, 0)` and not a microtask, because the rebuild it may
  ask for is the driver's own `setDesired(false)`/`setDesired(true)`, which is
  ignored while `pending` is still `'create'`. And a stale answer is NOT
  reported as a failed creation: the window is built and usable, and three stale
  answers would exhaust the create budget and leave the module with no overlay
  at all. On the non-stale path the reconcile re-arms both guards, so the
  "already the right canvas" comparison stays live. An unknown game monitor is
  never stale — that is the pre-POE-237 primary fallback — and neither is a
  build that KNEW where the game was and could not go there, which is POE-237's
  own soft failure and would rebuild onto the primary every time. The reconcile
  does NOT honour the config-session deferral: the deferral works for a notice
  because the next notice still rebuilds, and here there is no next notice.
  Nothing is being dragged that early, and a session opening across the rebuild
  waits it out inside `WIDGET_WINDOW_WAIT_MS`.
  The build/rebuild/notice orchestration lives in `overlay/widget-window.ts` (`createWidgetWindow`), one instance per monitor-sized window, and the notice decision is `monitor-choice.ts`'s `monitorNoticeAction`.
- The widgets are declared in
  `desktop/src/lib/overlay/widgets/widget-registry.ts`, keyed
  `"<module>.<widget>"`, with shipped defaults in CSS pixels; their placements
  are persisted in PHYSICAL, window-relative pixels in `Settings.widgets`. That
  unit is also capture pixels, because the window and every capture are the same
  monitor — the game's, by construction on both sides since POE-237 (the window
  is built on it, `capture::capture_screen` grabs it, and `ssot.screen` carries
  its id and origin) — so a user-placed widget and a game-anchored one need no
  conversion between them beyond the window's own scale factor.
- The `lab` widget window follows GAME FOCUS only; its compass, map and timer
  widgets share one lab nav session owned by the lab window page, while each
  widget keeps its own visibility and in-lab rule, so they can stay hidden
  outside a lab without hiding the window that hosts them.
- **The shipped widget list.** Nine: three temple widgets, the Lab comparator,
  Lab compass, Lab map, Lab timer, the Lab font alerts and the Merc verdict:
  `temple.offers` — the OFFER BOXES (POE-249), `anchored`, one box per architect
  block on the side panel in the panel's OWN order (box `i` mirrors `offers[i]`,
  so "upper = the upgrade" is the common case and not a rule), stacked in the
  SCREEN's left margin, each level with the block it mirrors and, since
  2026-09-06, on its block's SIDE of the panel's diamond — the game prints the
  first block top-right and the second bottom-left, so the top box sits
  `STACK_STAGGER_CSS` (175 px, measured off the owner's redrawn screenshot)
  right of the column and the lower one on it. A box carries
  the room the kill BUILDS and its kind and tier, its value rows, the tier
  ladder, the architect line and the warning-only market age line. The advisor's pick wears a 2 px
  cyan frame — the same cyan as the room widget's kill glyph — and that frame
  IS the pointer; the other box is faint.
  **The keep window** (POE-439 variant C) is a third, fixed 164×66 box that
  `TempleOfferBoxes.svelte` draws in the same anchored layer, so it shares the
  offers' one dismissal. `keepWindowPlacement` (`temple/overlay-geometry.ts`)
  centres it in the band left of the upper box (`upper.x − STACK_STAGGER_CSS`
  to `upper.x − STACK_GAP_CSS`), level with the box's middle. It first tries
  that left rect, then the rect 8 px right of the upper box at the same y;
  both must fit inside the host and avoid all read regions and placed boxes.
  If both fail, `avoidRects` searches from the left rect inside an 8 px host
  inset, with every blocker grown by 8 px except the upper box, which it may
  touch. No free spot means no keep window. No upper box or no read regions
  returns null first; a timeout of Off also hides it. It shows the countdown, a *Pause*
  button (72×22, `data-hot data-action="temple.keep"`) and a *Close* button
  (66×22, `data-hot data-action="temple.close"`); it names no dismissal key.
  One forwarded click on Pause calls `createDismissal`'s `pause()`; the keep is
  one-way, with no un-pause. Paused, it reads `TIMER STOPPED` and withdraws
  Pause's hot rect; a re-read keeps it Paused with the timer stopped. The
  dismissal's show gate is the sheet status AND the advice, so an area change
  (`slice::clear_advice` nulls the advice, keeping status and read stamp) ends
  the keep and the next read counts down again. One
  forwarded click on Close, in either state, calls `close()`, which hides the
  boxes and the window together exactly as the dismissal key or an area change
  does. The route registers both actions without `interact`, which would
  restart the countdown. `.anchored-layer` is `pointer-events: none`, so `WidgetHost`
  re-enables `[data-hot]` under it as it does under `.widget`; otherwise
  `elementFromPoint` could not find the button.
  They live with the SHEET and go when it closes. They REPLACE `temple.advice`,
  POE-244's single kill callout, which named one block and left the block the
  player was choosing against off the overlay entirely; `temple.door` — the ROOM
  WIDGET, user-placed and persisted, the same isometric rectangle the side panel
  draws, with every corridor the read settled in the game's own colours (green
  open, red closed), the advisor's door bigger and purple, the door a SECOND
  Stone of Passage would buy in the same purple at half opacity and a radius
  between the two, and BOTH kills marked by a cyan glyph on their own architect
  icon spots inside the room — the block the advisor did NOT choose at a quarter
  opacity (POE-248). POE-249's `temple.waiting` notice moved into the global
  `prompt.read` widget (POE-388); its stored row is inert.
  `mercenary.verdict` — the MERC VERDICT widget, user-placed and persisted in
  `Settings.widgets`, with its height following content and its width offered
  by `resizable: 'width'`.
  `lab.comparator` — the LAB COMPARATOR widget, user-placed and persisted in
  `Settings.widgets`, filling its shipped 630×250 box.
  `lab.compass` — the LAB COMPASS widget, user-placed and persisted in
  `Settings.widgets`, filling its shipped 300×280 box until it is resized;
  `lab.pathstrip` — the LAB MAP widget, user-placed and persisted in
  `Settings.widgets`, filling its shipped 450×180 box until it is resized;
  `lab.timer` — the LAB TIMER widget, user-placed and persisted in
  `Settings.widgets`, filling its shipped 160×50 box until it is resized; the
  digits scale with that box.
  `lab.fontalerts` — the Divine Font craft alert stack (POE-328), user-placed,
  display-only, default right of `placements.lab.font` via
  `fontAlertsDefaultPlacement` (left fallback, null on the empty-set rule).
  **Faint is the alternative** is one rule across the temple's widgets: the
  conditional door, the unchosen kill and the offer box the advisor did not pick
  are all drawn and all dimmed, so everything at full strength is a thing to do
  now. It is the read that check items below
  test, not the opacity numbers.
  **What the temple overlay deliberately stopped showing in POE-244**, all of it
  still on the Temple page: the reader's status lines (`reading…`, `between
  rooms — layout only`), the top gamble and its risk %, the unread-plate badge,
  the marker-fallback notice in full, and the advisor's `warnings` list. The
  overlay is for seeing; the page is for reading. Two things did NOT move —
  `doorWarning()`, on the door widget, because it says do not act on the shape
  it sits under and that widget is the one still on screen while the player is
  acting; and the `leaveMap` banner, which is a decision about the map rather
  than a reading. **Withheld since 2026-09-07** (owner): the wire never says
  `leaveMap` while `R5_WITHHELD` in `temple/slice.rs` holds, so neither banner
  renders; the surfaces stay for the day it is lifted.
  **POE-276 (owner, 2026-09-08) brings one `reading…` back, on the DOOR
  WIDGET only**: without it the seconds between the sheet opening and the
  verdict looked the same as a broken read. While the status is `reading` the
  widget draws one muted line with a beating dot at the foot of its column —
  the merc widget's status-line style — alone in its frame on an incursion's
  first read (no advice, no room yet), and under the previous room on a
  re-read, which stays drawn until the new result replaces it
  (`view.ts::doorWidget`). A reopen that answers `Reshown` never passes
  through `reading` and draws no line. Every other surface here still says
  nothing about the reader's state.
  On the first read of an app run an UNPLACED door widget has no board to
  anchor its default to — `temple.layout` is null until that read publishes,
  so `doorDefaults` returns null — and the line draws at the registry's shipped
  position; the widget then moves beside the game's diamond when the read
  lands. **Accepted by the owner (2026-09-11).** A placed widget draws the
  line where the user put it, and later reads of an unplaced one place
  correctly, because the last layout stays on the slice.
  **A retry round draws no line** (historical (superseded 2026-11-13, POE-389):
  there are no retry rounds and `readRetry` is always false; owner, 2026-09-11 — reversing the WI-1
  acceptance that let the line come back under the room ~650 ms after the
  verdict). A retry is one of the at most `RETRIES` partial rounds an unclean
  board is owed (`temple/run.rs`), and Rust flags it on the slice in the same
  publish as its `reading` (`readRetry`, decided by `run::read_is_retry` — the
  gate's own `LoopState::same_board`); `doorWidget` then leaves the widget as
  the verdict drew it. The webview cannot tell a retry from the next room's
  read from the status sequence alone, which is why the flag is Rust's. A
  first read, a Re-arm, a settings change and a new board — another epoch, or,
  only before the lock, a sheet walked or moved — are not retries and show the
  line. On a locked board (POE-282: read clean, or out of rounds) a walked or
  moved sheet is not read and draws no line. A retry inside
  the temple run after the sheet was closed and reopened in the same room is
  still a round of the same board, and draws no line either.
  **Retired again in POE-248**, after the first live session: the callout's
  ARROW (owner: no arrows anywhere — placement points, and the room widget's
  glyph is what survives the panel closing), the room widget's two text lines
  (`KILL <architect> → <room>` and `open <edge>`), and its grey UNSETTLED seals.
  A corridor the read could not settle is now drawn nowhere at all, and
  `doorWarning()` is what says so in words.
  The red CLOSED seals were retired with them and **came back the same day**,
  after the owner checked the build in game: hiding them was the wrong half of
  *"the seals add chaos"* — the grey was the chaos, and a room drawn with only
  its open walls is not the room the player is standing in. `sealVisible()`
  withholds one kind of corridor now, and one only.
  `temple.board` (the lattice redrawn over the game, POE-225) is RETIRED: the
  board is already on screen behind the window, and the copy cost space that has
  to be kept clear of the module's own OCR crops. Its persisted rectangle is left
  INERT rather than removed — Rust does not validate widget ids against the
  frontend registry (`set_widget_geometry` says why) and the host looks
  placements up by spec, so a row nothing declares is never read. **Since
  POE-249 the same is true of `temple.advice`'s WHOLE stored row** — the
  rectangle every machine that arranged the widgets before POE-244 has, and the
  `visible` flag too, which under POE-244 was the one part of that row still
  live. The offer boxes took a NEW id rather than inheriting `temple.advice`'s
  (different surface, different label), so nothing declares that row any more
  and nothing reads any of it. The consequence to know: a machine that had
  switched the CALLOUT off sees the offer boxes ON, because the Show checkbox
  now writes `temple.offers`'s own row — which is the honest answer for a
  surface that did not exist when that switch was flipped.
- **Two kinds of widget, and the host draws them differently.** A PLACEABLE
  widget gets a positioned box from `placementFor`, a Settings row, a persisted
  rectangle and a config-mode frame. An `anchored` one gets none of those: the
  host renders it through a second `anchored` snippet into a layer the size of
  the whole window, and the MODULE positions its own content inside that. The
  host cannot place one — where an offer box goes is a function of where the
  game drew the block it mirrors — so what it contributes is the window, the frame
  (`HostFrame`: the scale factor and the host box, both already resolved here, so
  the module does not ask the window a second time), the same `data-hot` claim,
  and the exclusion from Settings' POSITION column and from placement
  persistence. Anchored widgets are NOT drawn in config mode: there is nothing to
  arrange, and a box beside the red frames over the dimmed host would say
  otherwise. They DO keep a Settings row and a Show checkbox — an anchored widget
  the user cannot switch off is the one overlay surface with no control at all —
  so `overlayGroups()` lists them with `placeable: false`, which is what tells
  the page to print `placed by the game` where a rectangle would go, and the host
  honours `visible` in the anchored branch as well as the placed one.
- **A module may override an unconfigured widget's shipped position**
  (`defaultsFor`, POE-244). The registry's numbers are fixed CSS px, which is
  right for a widget whose default has nothing to do with the game; the temple's
  door diamond is the other case — it ships "beside the game's own diamond, below
  the panel, and clear of every read region", which depends on a board the host
  knows nothing about. Since POE-388 the temple's hook is `doorDefaults` alone
  (the waiting notice it also dispatched for moved to `prompt.read`, which
  needs no game-aware default). The hook answers with a
  replacement `defaults` and is used
  exactly where `spec.defaults` would have been, for an unstored widget's position
  and for what config mode seeds one at. A STORED placement outranks it: the user's
  placement is never overridden by a default, game-anchored or not. The
  consequence for a widget nobody has placed is that it FOLLOWS the panel as the
  panel moves, which is what "ships next to the game's diamond" has to mean.
  **The host REMEMBERS the last answer** (`lastDefaults`), and that is not a
  cache for speed. A widget-config session raises the window without starting the
  module's work (POE-241), so there is no board while the user is arranging and
  the hook answers null — config mode would seed the frame from the registry's
  fixed number while in play the widget sits beside the game's diamond, and Save
  would persist a position the widget has never been in. The remembered answer is
  the seed instead. When there has been no board at all this session the registry
  number is still the seed, and the config bar says so rather than pretending.
  A widget marked `derivedDefaultOnly` (POE-328, `lab.fontalerts`) is the
  exception in play: unstored and outside config mode, a null answer means it is
  NOT DRAWN — neither the remembered answer nor the registry rectangle stands in,
  because either could cover a region the module reads now (`unstoredDefaults`);
  config mode and a stored placement behave as above.
- **Nothing may cover a read region** (POE-244). The temple OCRs the side panel,
  the budget line and the panel's diamond, both boxes on every plate, and the beam
  patch at every corridor midpoint — 42 rectangles on a full board, published as
  `layout.rois` from `temple::run::read_rois`, which is the ONE builder over the
  six functions that own them (`run::panel_rect`, `run::diamond_rect`,
  `run::remaining_rect`, `panel::name_strip` + `panel::numeral_box` unioned per
  plate, and `Lattice::edge_midpoint` with `lattice::PATCH_HALF`). A surface drawn over one is OCR input the app
  wrote itself: a confident, wrong board with nothing anywhere reporting a
  failure. `overlay/widgets/widget-avoid.ts`'s `avoidRects` is the rule — the
  nearest position clear of every obstacle, or `null` — and `null` means the box
  is NOT drawn. Everything placed goes through it, the leave-the-map banner
  included: pinned top-centre it reached x 1200 on the committed 1920×1080 frame
  where the panel's crop starts at 1131. **There is no longer an exception.**
  POE-244 carved one out for the callout's arrow — a 3 px line may cross a crop
  where a filled box may not, with the arrowHEAD stopped `ARROW_STANDOFF_CSS`
  short of the block so the triangle did not land on its first glyphs — and
  POE-248 removed the arrow (owner: no arrows anywhere), and the exception with
  it: no PLACER output crosses a read region any more. That is the class this
  rule binds — a rectangle the user dragged is still outside it, which is why
  the Debug-capture item below tells you to blame a drag rather than a defect.
  The rects are published
  rather than recomputed in TypeScript for the usual reason — a copy of any of the
  five constants would drift with nothing to fail — and `neverCoverRects` returns
  an EMPTY list both when there is no layout and when the scale factor has not
  resolved, which the callers must read as "place nothing yet" and never as "the
  screen is free". **All three placers state that themselves rather than
  inheriting it**: `offerStackPlacement`, `bannerPlacement` and
  `doorDefaultPlacement` each return null on an empty set (for the offer boxes
  that is null per BOX), and `doorDefaults` in the route repeats it so no
  default is offered to the host at all. The banner is
  why the rule is stated per placer instead of once at the caller — its wanted
  position (top centre) is a function of the HOST alone, so an empty obstacle list
  did not withhold it, it PLACED it, straight over the panel crop the next tick
  reads. A `null` anchor covering the same case in the retired callout was a
  coincidence, not the rule. What the rule does NOT bind is a rectangle the USER owns — a
  stored placement, or the registry default `placementFor` falls back to. Those
  are visible, attributable and one drag from fixed; see ADR-019's carve-out.
- `WidgetHost.svelte` owns placement and hot rects. Its forwarded action
  boundary and per-widget registrations follow
  [ADR-029](adr/029-overlay-widget-action-boundary.md).
  Any `data-hot` element is claimed; a window with no such content is display-only.
- **Hot rects and `has_content` are one declaration, not two.** `hit_test` skips
  a window whose `has_content` is false before it reads a single rect, and the
  flag starts false, so `use-hot-rects.ts` sets it from the rects' emptiness —
  armed when the first rect appears, cleared when the last goes away and on
  teardown. A host that only sent rects would have every button it draws
  swallowed by the game, silently. The five older overlays each set the flag
  from their own content rule; a widget window has no separate rule, because
  "drawing something clickable" and "claiming a rectangle" are the same
  statement out here.
- The host is mounted UNCONDITIONALLY by the module's route; the module's own
  content rule is applied inside the `content` snippet, which receives
  `(spec, configMode)`. A host behind an `{#if}` has no `widget-config`
  listener while the module is drawing nothing, so a window flipped into config
  mode then would be genuinely interactive with no Save and no Cancel on it. In
  config mode a widget with no content draws a placeholder carrying its name, so
  an empty frame is still identifiable and still draggable.
- **A placement written from outside the window is announced.**
  `set_widget_geometry` emits `widget-geometry-changed {module}` with
  `emit_to(module)`, and the host re-reads its map on it — outside config mode
  only, where the draft rectangles are the truth and a Save is committing one
  widget at a time. Settings' Show checkbox is the writer this exists for:
  without the notice, a widget switched off stayed on screen until the overlay
  was next rebuilt, and the checkbox looked like it had done nothing.
- A widget is CONTENT-SIZED until the user drags an edge: Save persists
  `width`/`height` of `0` unless that widget was resized in this config session
  or already had a non-zero stored size, and `placementFor` reads a zero size
  back as "let the content decide" while applying the registry's shipped width
  as a `max-width`. Persisting the measured size on every Save would pin every
  widget in the module the first time any one of them was moved.
- A `fill` widget is the explicit-size exception for a former window's page:
  until a resizable one is resized it uses `defaults.w × defaults.h` with no
  ceiling, and a non-resizable one always uses that shipped size.
- A widget with `resizable: 'width'` offers only left/right resize edges. Save
  writes its width with `height: 0`, and the placed box keeps that width while
  its height remains content-driven. Until a width is stored, the box takes the
  shipped `defaults.w` as its width, not as a `max-width`, so content that hugs
  one edge of the box (the merc strip's outer-side rule) has slack to do it.
  In config mode, its frame keeps the height measured when the session opened;
  the width-only guarantee applies to the placed box and to what Save writes.
- **A stored placement is REBASED first and clamped second** (POE-239). Every
  placement carries the host size it was made against (`host_width` /
  `host_height`, physical px, written on every Save), and `rebase()` scales the
  rectangle by the two axis ratios before `clampToHost()` sees it, so a widget
  placed two-thirds across a 3840×2160 monitor is two-thirds across a 1920×1080
  one. The clamp stays as the LAST-RESORT safety — an unknown host, an aspect
  change, a widget wider than the new screen — and nothing else: on its own it
  could only pin the widget to an edge, and the next Save wrote that edge back
  over the user's intent permanently. Run 4K → 1080p → 4K, `rebase()`'s OWN
  arithmetic returns the rectangle to within the two pixels its two roundings
  cost — a claim about that function and not about a real trip, which also goes
  through `cssRect()`, the clamp and `sizeToPersist()` and is not measured
  end to end. A widget that carries a size keeps at least `MIN_WIDGET_SIDE_CSS`
  of it through the rebase (converted with the window's scale factor, the same
  floor a live resize stops at), because a frame shrunk under its own grab zone
  has no interior to drag and no edge to pull, and config mode is the only way
  back; a width-only row floors its width only; a content-sized `0 × 0` is
  not a size and stays `0 × 0`. A row with `0` for either host field is
  UNKNOWN — every row
  written before the field existed, and every row Settings' Show checkbox
  writes from a window that does not know the overlay's size — and is never
  rebased, so those behave exactly as they always did.

- **The config bar is placed against the WIDGETS, not against the window**
  (POE-245). The host is a whole monitor, so the bar's shipped position — 24 px
  above the bottom edge, centred on the screen — put the only controls that
  window has a thousand pixels from the widgets they act on, at 11 px of type;
  the owner's report was that it could not be found at all. `configBarAnchor()`
  (`overlay/widgets/widget-config-bar.ts`) anchors it to the bounding box of the
  widgets being arranged: above the cluster by preference, because the pointer
  is inside a widget for the length of a drag and a bar below it sits under the
  hand; below when there is no room above; the top of the host when neither
  fits. Everything is clamped into the host, so no answer can put Save off the
  edge of the monitor. Config mode also DIMS the whole host, which is the
  affordance a 3 px frame per widget was not: the previous session announced
  itself only by those frames and that strip, so pressing Configure and looking
  at the game told the user nothing. The bar's size is measured out of the DOM
  rather than assumed, because a refused save names itself in it and that copy
  is variable-length.

### Config-mode ordering contract

Config mode is IN-WINDOW, and the order the three steps happen in is what makes
it recoverable. Settings asks for it — it emits
`widget-config-start {module}` and nothing else — and
`$lib/overlay/widgets/widget-config-orchestrator.ts` does the steps, with its
ports built in `routes/(app)/+layout.svelte`, the file that owns every overlay
window's creation and keeps the listeners. In this order:

1. Ensure the module's window EXISTS and is SHOWN — creating it force-shown if
   the module is off or the game is not focused, the `set_debug_mode` path for
   one label. A window that is not on screen cannot be arranged, and one that
   does not exist has nothing to receive the event. "Creating it" is the layout
   RAISING THE MODULE WINDOW'S DESIRED STATE for the session and waiting for the
   label: a module-coupled overlay's desired state is
   `(module flag && feature grant) || widgetConfigLive(label)`, and
   `module-lifecycle.ts`'s driver is the one builder either term goes through,
   so a second creator here would be two builders racing for one label. **NO
   MODULE WORK STARTS** (POE-241, owner decision): the window is raised, the
   Rust module loop stays spawned by the module flag alone (`modules.rs`
   reconcile), and arranging widget positions therefore runs no capture loop and
   no OCR. Ending the session drops the record, which lowers the desired state
   again and lets the driver tear the window down when the flag is off.
2. `set_overlay_config_mode(label, true)` — the Rust flag first, so the mouse
   hook is already leaving the window alone before it becomes interactive.
3. Emit `widget-config {module, on: true}`, **webview-scoped** to that label.

What step 1 forced — the visibility — is RECORDED and undone when the session
ends (`$lib/overlay/widgets/widget-config-session.ts`). Both wrong answers are
silent: forgetting the hide leaves an overlay standing over a game the user had
it hidden for, and hiding one the poller has since shown takes their overlay
away with no toggle touched. One qualifier on the restore: the hide is VETOED
when the game is focused by the time the session ends, because the poller has
already shown that window and wants it shown — restoring "hidden" is a restore
only while the reason for hiding still holds. The hide also runs BEFORE the
record is dropped, since dropping it is what lets the driver destroy the window.

**ADR-014 needs no exception for this flow.** Because the session raises the
window and never the module flag, the work toggle still governs only the
module's Rust background tasks and the view surface still costs nothing — the
work/view separation the ADR decides is intact, not carved out.

A start that never reaches a host — no window appeared, or the command failed —
restores the same way and emits `widget-config-end` itself, or Settings sits on
`Configuring…` waiting for a window that does not exist. A start emits
`widget-config-opening {module}` when it picks the request up and
`widget-config-open {module}` when config mode is actually on; the first buys
Settings' opening deadline one more period, the second stands it down. That
deadline bounds the OPENING only and never the arranging session, which ends
when the user presses Save or Cancel however long they take — and it must not
abandon a start still in flight, which would set config mode on a window it had
just torn down.
Waiting for a window means waiting for the driver's `built()` marker, not for
`getByLabel` to answer: the label exists the moment the constructor returns,
while `tauri://created` — and the self-hide at the end of it — is still running.

Three things then have to leave that window alone while it is being arranged,
and each of them used to hide it or re-arm click-through underneath the user:
the mouse hook (`config_mode` in the registry), the RUST FOCUS POLLER — whose
hide branch now consults `overlay_hook::config_mode(label)` as well as debug
mode, because it acts on TRANSITIONS and one `Other` window taking the
foreground mid-session would hide the window for good — and the window's own
creation path, which ends by hiding itself when the game is not focused and
must skip that when it was built FOR a config session (the user is in Settings,
so the game is never focused then). `get_overlay_config_mode` is hard-false off
Windows: the flag lives in the mouse-hook registry, which is a Windows
structure, so a Linux dev build never enters config mode through the catch-up
path and only the event drives it there.

The host ALSO queries `get_overlay_config_mode(label)` once on mount, chained
onto its `widget-config` listener so the listener is registered FIRST — `listen`
is itself async, and a query that ran beside it could answer false, then miss
the event that arrived before the listener existed. That query is the catch-up
path for step 1 creating the window: such a window has no listener when step 3
fires, and without the query it would sit interactive with no Save and no
Cancel. Because the flag is set before the emit, the query cannot miss it. The
two paths may therefore both fire, which is harmless: entering config mode is
idempotent, so a second Configure press — the user's way out of a window that
somehow missed both — re-emits safely and never reseeds a drag in progress.

The host owns the way out. Save writes every widget of the module through
`set_widget_geometry` — committing only the ids whose invoke RESOLVED, and
staying in config mode with the failure named in the Save/Cancel bar if any
rejected — and Cancel re-reads the persisted map rather than restoring a
snapshot taken on the way in (config mode can begin before the first read has
answered, and restoring an empty snapshot would wipe every placement).

**The exit is ordered the same way the entry is, and for the same reason:
nothing local changes until Rust confirms.** Both paths call
`set_overlay_config_mode(label, false)` FIRST and keep local config mode — the
widget frames, the draft rectangles and the Save/Cancel bar — until it resolves.
Only then are the draft dropped and `widget-config-end {module}` emitted, which
is what the layout restores the window's visibility and drops the session
record on, and what Settings clears its `Configuring…` button and re-reads the
placements on.

Clearing config mode first was the bug (POE-227): it removed the only controls a
monitor-sized overlay window has while the window was still interactive, and the
failure was logged rather than shown — an invisible, always-on-top rectangle
eating every click over the game with nothing on it to press. Emitting
`widget-config-end` on that path made it worse, ending the session everywhere
except on the window the user was stuck inside.

**A refusal RE-ASSERTS config mode before it shows the error, and that is not
belt-and-braces.** Read the Rust side's asymmetry first: on the way OUT,
`set_overlay_config_mode` clears its own registry flag and re-applies
`WS_EX_NOACTIVATE` even when `set_ignore_cursor_events(true)` failed, then
returns the error. Leaving the flag set would strand the window — the hook skips
a config-mode window and would never repair it. That is right for Rust and it
costs the host its retry: with the flag cleared the hook resumes repairing
`WS_EX_TRANSPARENT` on the next mouse move, so within one twitch of the cursor
the window is click-through again and the bar the host just decided to keep is
no longer clickable. So the host sends `set_overlay_config_mode(label, true)`
before rendering the failure, and the wording turns on whether THAT landed:
re-asserted means "press Save or Cancel again", and a re-assert that failed too
means the window cannot be recovered from the inside and the way back is
Configure in Settings. The decision is `configExitDecision` in
`$lib/overlay/widgets/widget-config-exit.ts`.

**The widget-config orchestrator puts a floor under a session that never ends.** Because the host
can now decline to leave config mode, `widget-config-end` may never arrive —
and everyone outside the window is waiting on it: Settings on `Configuring…`,
the window force-shown, and a window that only the session is holding up. So
`widget-config-orchestrator.ts` arms a deadline where Settings' opening deadline
stands down (on `widget-config-open`) and clears it in its `end`; if it
fires, it logs and runs `abandonWidgetConfig`. Ten minutes: far above real
arranging (the session ends when the user presses Save or Cancel, however long
they take) and far below "for the rest of the process", which is what a
monitor-sized interactive rectangle over the game would otherwise cost. A second
Configure press re-arms it, which is the honest reading of the user saying they
are still working.

**An abandon has to reach the WINDOW, not just Settings.** The host listens for
`widget-config` and nothing else, so restoring the visibility and the button
while saying nothing to the window would leave Rust's `config_mode` set — the
re-assert above puts it back on a refused exit — and with it a monitor-sized
interactive rectangle the mouse hook deliberately skips, now with no Settings
button left to explain it. `abandonWidgetConfig` therefore does the window
first, in three steps, and only then restores and emits the end:

1. `widget-config {on: false}`, webview-scoped. The HOST owns the Rust call —
   its handler runs `exitConfig` — so the ordinary path keeps one owner and the
   host clears its own frames, draft and bar.
2. `set_overlay_config_mode(label, false)` direct, as a belt. It covers a host
   that is unreachable (no listener, a window mid-teardown) and one whose own
   exit REFUSED, which has just re-asserted config mode and would otherwise
   leave the flag set behind us. On an abandon the layout wins: the session is
   coming down whether the window agrees or not.
3. The same event again. Free when the host has already exited — `exitConfig`
   returns immediately when it is not in config mode — and it closes the gap
   step 2 opens: a host that refused in step 1 is still drawing frames over a
   window that is click-through again, and this repeat is the retry that now
   succeeds, because step 2 has already put Rust where the host needs it.

The same three steps run for a start that never got as far as a host, where the
belt and the repeat are expected to find nothing. No per-window config flow
remains; this path covers widget config sessions only.

## Current data and lifecycle behavior

- Shared main-window status is event-driven through `status.svelte.ts`.
- The Lab comparator widget polls Rust-held comparator data every 500 ms.
- The lab window's session polls compass settings every 2 s and reconciles
  navigation from lab-nav events and one catch-up replay, starting with the
  first shown nav widget and stopping with the last.
- Game focus is determined in Rust by a `GetForegroundWindow` poller; Client.txt
  focus events are not the authority.
- Client.txt uses filesystem notifications with a five-second polling fallback.
- The `LabFinished` navigation event arms the font context; the read key
  triggers each capture and OCR of the panel. The third Aspirant's Trial is
  logged but does not arm anything.
- The merc verdict overlay does not render `mercenary.trade` yet (POE-202).
  The search state reaches every window on the slice regardless, and both
  pieces the Mercenaries page draws it with are already cross-window for that
  reason: `$lib/components/TradeListings.svelte` rather than a component
  beside the Comparator, and `$lib/mercenaries/trade-view.ts` rather than
  wording inside the page.

Do not summarize the desktop architecture as “no polling.” Use the mechanism
owned by the specific state path.

## Runtime-earned observations to preserve

The following were recorded during Windows/WebView2 debugging and remain
relevant constraints even though static code inspection cannot prove every
runtime failure mode:

- Cross-window JavaScript window operations and events have returned stale data
  or failed silently; prefer work performed in the owning window, Rust commands,
  or the established Rust-backed polling path.
- WebView2 child HWNDs defeat parent-only `WM_NCHITTEST` handling.
- HWND access immediately after creation can fail; the click-through command
  delays setup while WebView2 initializes. The delay is runtime-earned and
  stays; what the command no longer does is return before it has elapsed.
- `focusable: false`, `WS_EX_NOACTIVATE` alone, and Tauri cursor-ignore APIs did
  not provide selective interaction reliably.
- `onMount` was observed not to run reliably in overlay windows; established
  overlay initialization uses rune effects/listeners.
- Destroying a transparent always-on-top WebView2 window from its own click path
  has left Win32 mouse capture stuck. Configuration Save/Cancel is coordinated
  by the owning main-window flow.
- The WebView2 transparency resize workaround can disturb position, so exact
  physical position/size is applied after creation.
- Windows removes a `WH_MOUSE_LL` hook whose proc exceeds
  `LowLevelHooksTimeout` (300 ms by default) and reports nothing **(from
  training data; not yet reproduced on this app — smoke item 9 is the
  acceptance)**: the process keeps its `HHOOK`, `overlay_hook.rs`'s
  `HOOK_CLAIMED` stays set, and every symptom is silent — overlay buttons stop
  responding and the `WS_EX_TRANSPARENT` repair stops, with no log line. The
  message-loop thread therefore runs a watchdog every `WATCHDOG_PERIOD_MS`
  (3 s, a tunable guess): it samples `GetCursorPos` and the stamp the hook proc
  writes, and re-installs in place when **the cursor moved between two samples
  and no callback landed at or after the earlier one** —
  `overlay_hook::hook_is_dead` (POE-238). What it CANNOT detect: an idle cursor
  is not death, so a hook removed while the user's hand is off the mouse stays
  unnoticed until the next movement; a cursor `GetCursorPos` could not read is
  treated the same way (unreadable is `None`, never a stand-in coordinate) and
  is reported on its own first/every-tenth cadence; and a hook that is merely
  slow reads as healthy. Every watchdog line is gated by
  `overlay_hook::Cadence` — first, then every tenth of a consecutive run —
  because `app_log` is a synchronous write plus an emit on the hook thread, and
  successful re-installs need that gate as much as failures do: a proc that
  chronically blows the timeout is repaired and re-broken indefinitely. The
  claim is deliberately never released around the re-install, and the mouse
  path is deliberately limited to one `Relaxed` `AtomicU64` store — both are
  what keep the recovery from becoming the next timeout.

- Windows' exclude-from-capture affinity (`SetWindowDisplayAffinity`,
  `WDA_EXCLUDEFROMCAPTURE`) removes a transparent always-on-top WebView2 window
  from xcap's monitor grab entirely — omitted, not blanked: game pixels where it
  stood — and, held permanently, from the player's own screenshots too
  (measured 2026-09-07 on the PC, first through Tauri's `contentProtected`, then
  through the per-grab hold in `capture.rs`, ADR-023). Set and cleared around a
  single grab it produced no visible flicker on that machine at the 2 s / 10 s
  cadence. One machine: a flicker report from elsewhere is new evidence, not a
  contradiction, and the status-gated hold in ADR-023's alternatives is the
  fallback that keeps the design. Overlapping grabs from different threads
  share the exclusion through a per-handle count in `capture.rs`
  (`AffinityLedger`), so one grab finishing cannot clear it under another
  (desktop M1, 2026-11-12).

- 2026-11-29: every lab overlay stopped showing mid-run while its window
  existed, its page's JavaScript ran and no `show()` failed. An alt-tab out
  and back left it blank. A main-window reload rebuilt the overlays and
  restored them. The available logs left both rendering and window order
  as possible explanations.

- 2026-12-03 (POE-532, Operator observation): all five overlays were visible,
  full-screen and had `WS_EX_TOPMOST`. `EnumWindows` placed them below the
  focused game. A nonactivating `HWND_TOPMOST` call raised each overlay and
  restored it on screen. The order held at the last check about 20 s later.
  What moved the overlays below the game remains unknown.

- `src-tauri/src/overlay_health.rs` samples visibility, `WS_EX_TOPMOST` and
  window order for all five overlays. It logs the sampled `above_game` value
  as `true`, `false` or `unknown` in `overlay focus:` and `overlay heal:` lines.
  One poll after held focus gains, it logs the sample before issuing any
  repair. That puts the first repair request within two nominal seconds of
  gaining focus. Returning from our own window keeps held focus and uses the
  next five-tick check.

- A visible overlay below the game gets a nonactivating topmost re-assert.
  Visibility, style and heartbeat faults also re-show the window. A later
  check can request a rebuild through the main window, at most once per
  overlay every 10 min. Unknown order leaves an order repair pending unless
  a separate fault takes over. The route reports a `requestAnimationFrame`
  probe about every 10 s. The heal only judges probes started after it saw
  the window visible or requested a re-assert. Tauri's window hide leaves
  the WebView2 controller's `IsVisible` untouched.

Do not delete these observations merely because a future code path appears
simpler; reproduce the Windows behavior first or supersede them with a dated
regression test/decision.

> The temple module's arming / detection / OCR / show-hide ORDER is normative in
> [TEMPLE-LIFECYCLE.md](TEMPLE-LIFECYCLE.md) (POE-249); the smoke items below test the rules it names.
> Since 2026-11-13 (POE-389) the temple reads on the read key, once per press, under
> [Screen reading (GGG policy)](#screen-reading-ggg-policy); smoke items labelled historical describe the retired detect loop.

## Windows smoke checks

### Replaying a saved capture (no game needed)

The Temple page's **Debug capture** takes an optional file path (POE-124, bfc3174): paste the
full path of a dump's `screen.png` and the button reads **Debug read file** — the whole read
path (anchor, ROIs, marker read, panel OCR, advisor) runs on that image on the real WinRT OCR
engine and writes a new dump. The regression board is the 2026-09-03 laptop capture,
`%APPDATA%\profitofexile\temple-debug\1788438639673\screen.png` (1920×1080, Lightning
Workshop at C1). A pass (measured 2026-09-04 at 970470d): anchored at temple scale ≈ 1.0 with
no search (`anchoring on the remembered screen scale …` or the scale table), `panelRect`
≈ [1131,5,543,453], `diamondRect` ≈ [1312,118,200,200], `markerError` null (6/6 seals),
`panel — 2 architect block(s)` naming Hayoxi (upgrade → Omnitect Reactor Plant, the room's pre-3.30 name; 3.30.0: Grand Reactor) and Xopec
(change → Explosives Room) with rects in `ocr-lines.json`, title Lightning Workshop.

To drive it without touching the UI (from WSL, while `npx tauri dev` runs): start a SECOND
instance of the debug exe with its own WebView2 browser process and a devtools port —

```
powershell.exe -NoProfile -Command "$env:WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS='--remote-debugging-port=9222'; $env:WEBVIEW2_USER_DATA_FOLDER='C:\Users\<you>\AppData\Local\profitofexile-smoke'; Start-Process '<win repo>\src-tauri\target\debug\ProfitOfExile.exe' -WorkingDirectory '<win repo>\src-tauri' -PassThru"
```

(without the private user-data folder the argument is ignored — WebView2 shares one browser
process per folder), then run `desktop/scripts/smoke-cdp.mjs` ON WINDOWS
(`cmd.exe /c "cd /d <win repo> && node scripts\smoke-cdp.mjs <screen.png>"`): it finds the
`localhost:1420` page target and invokes `temple_debug_capture` with the path, printing the
report. **Stop the second instance before any Rust rebuild** — a running exe blocks
`tauri dev`'s relink. This is how POE-230/234/243 were accepted on real pixels after the
temple session was gone.

Before any Windows build, run `make desktop-check-windows`: it type-checks the
`cfg(windows)` half of the crate (overlay hook, click-through setup, capture)
against the `x86_64-pc-windows-gnu` target inside the desktop image, which the
Linux `cargo check`/`cargo test` gates never compile. It is a type-check only;
the build itself still happens on Windows CI.

Static gates cannot reach the checks below; run them on a Windows build after
touching the named path.

- **Temple read before Incursion entry** (POE-439, AC-1): open the temple
  sheet before entering the Incursion and press the read key once. The rooms
  comparator must show at once from that read.
- **Temple keep window** (POE-439, AC-3): with a dismissal timeout set, read
  the sheet and click *Pause* in the window left of the upper offer box. The
  click must not reach the game, the window must read `TIMER STOPPED` with no
  key name, and the boxes must outlive the timeout. *Close*, the dismissal
  key, then separately an area change, must each hide the boxes and the
  window; *Close* must also work before Pause is clicked.

- **Widget overlay, click-through and the hot rect** (POE-225): with the temple
  module on and the game focused, click the game through an empty part of the
  fullscreen window AND through a widget — both must reach the game. Then start
  the app in debug mode and toggle the module off and on, so the window is built
  with `?debug` and the temple DOOR widget draws its `data-hot` probe: a click
  on the probe must log `hot-rect probe clicked`, and a click one pixel outside
  it must reach the game. A probe that does nothing means the declaration or the
  `overlay-click` listener is wrong; a click beside it that does NOT reach the
  game means the withdrawn/declared rect is too big. **This needs a live temple
  board on screen**, not just the module enabled: the probe sits inside the door
  widget's snippet, which the route draws only when there is a room read
  (`overlayShowsDoors` plus a published diamond). Outside a temple the window is
  up and the widget renders nothing, so there is no rect to click and the check
  proves nothing. Since POE-244 the probe is on the DOOR widget and not the
  panel-side one: that surface — the kill callout then, the offer boxes since
  POE-249 — is anchored, so it is not placed by the user and is not drawn in
  config mode, and the probe belongs on a surface that behaves like every other
  widget. That moved its precondition too — the door widget needs a
  published `layout.diamond`, which means a read that settled a CURRENT ROOM, so
  **run this standing IN a room**. A board read between rooms
  (`no_current_room`) draws no diamond and therefore no probe.
- **Click-through actually applied, on every overlay** (POE-227): the command
  now awaits its own setup and returns a failure, but only Windows can produce
  one. Toggle each overlay on with the game focused and click the game through
  it. Then force the failure path once if you can (a label destroyed inside the
  ~1 s wait — toggle the temple module off and straight back on): the temple
  window must not be left standing, `module-lifecycle.ts` must log a retry, and
  the app log must carry the `set_overlay_clickthrough` reason. The Windows
  branch of this command is TYPE-CHECKED by `make desktop-check-windows`
  (`clickthrough_setup`, `clickthrough_belt_passes`,
  `overlay_hook::is_transparent`); only the behaviour is smoke.
- **Leaving widget-config mode** (POE-227): with the temple widgets being
  arranged, press Save and then, in a second session, Cancel. Both must close
  the session — the frames go, the bar goes, Settings' `Configuring…` clears,
  and the window visibility returns to what it was (the module flag was never
  touched: check the Modules row is exactly where you left it). This is
  the ORDERING check: `widget-config-exit.test.ts` pins only the decision, and
  the sequence that consumes it (invoke first, keep the bar, re-assert on a
  refusal, emit `widget-config-end` only on the Ok) is in `WidgetHost.svelte`,
  which has no unit-test harness.
- **A REFUSED exit from widget-config mode** (POE-227): if
  `set_overlay_config_mode(label, false)` ever rejects, the red frames and the
  Save/Cancel bar must REMAIN with the reason in the bar, and — this is the half
  that is easy to get wrong — the buttons must still respond after the cursor
  has moved across the window, which is what the re-assert buys. A bar that
  disappears is the original POE-227 regression; a bar that stays but stops
  responding means the re-assert is not being sent or is failing silently, and
  the wording must then be the "press Configure in Settings again" one.
- **A widget-config session that never ends** (POE-227): leave a session open
  past `WIDGET_CONFIG_SESSION_MAX_MS` (10 min) without pressing Save or Cancel.
  The layout must log that it is ending the session from its side and run
  `abandonWidgetConfig`: Settings' button leaves `Configuring…`, a window this
  flow raised for a module whose flag is off must go away rather than stay
  standing, and — the half that is invisible from Settings — the WINDOW must
  come out of config mode
  with it. Check the last part by clicking the game through where the widgets
  were: a click that does not reach the game means the abandon restored the
  outside and left the window interactive, which is the POE-227 N1 regression.
- **Lab comparator width, after widget migration:** with the Lab comparator
  widget open on a gem, the widget box is 630 × 250 and its `.table` has a
  560 px `border-box` outer width (the prior standalone `content-box` width was
  582 px after its 10 px padding and 1 px border). Check that no column is
  clipped inside the new box. `WidgetHost.svelte` owns the `border-box` reset;
  `routes/overlay/+layout.svelte` deliberately leaves `box-sizing` alone,
  because the `/overlay` config-and-preview window that shares it predates the
  widget engine and is laid out under `content-box`.
- **Merc widget, after a row-count change**: let the widget redraw at a
  different height — open a recruit window with a different number of rows —
  then confirm the verdict and status remain visible, with no clipped last row.
  Enter widget config and set a width, then repeat with a different row count:
  the panel must stay within the widget box and hug the edge selected by its
  side logic. A retire leaves the widget on screen for only the 4 s linger, and
  `idle` throughout it.
- **Merc widget, first paint**: starting the module must not flash a large empty
  panel. The host draws the content-sized widget only when `overlayShown` says
  it is shown. The waiting line shows for 4 s after the start and then the
  widget clears; a widget still showing "waiting for a mercenary" a minute
  later means the idle linger
  (`overlayShown` / `lingerAdvance`) is not being advanced by the route.
- **Merc read on press** (POE-390): open a recruit window and press the read key
  once → exactly one `Merc: read on press — …` line in `app.log`. Hover a
  support the widget marks `?` and press twice within 10 s → the cell confirms.
  Close the window and press again → the router's no-match guidance when no
  other mechanic matches; a losing merc probe leaves the held capture alone
  (POE-409). Between presses no merc capture line appears.
- **Merc header, across re-detects** — **historical (superseded 2026-11-13,
  POE-390)** (added after the 2026-08-25 smoke, where
  the header blinked between the mercenary's name and its class every two
  seconds): keep one recruit window open and watch the header line for at least
  three re-detects. Fields may only be FILLED IN, never blanked or swapped for a
  shorter or glyph-prefixed reading, and the name must never equal the class. A
  header that changes back and forth means the sticky merge (`read.rs`'s
  `merge_header`, applied in `run.rs`'s detect tick) is not being applied to the
  published capture.
- **Merc widget, the done state** — **historical (superseded 2026-11-13,
  POE-390)**: with a recruit window open, hover every cell
  the widget marks `?` or `✕` until the status line reads `done · N rows · all
  icons read`. From then on the log says `capture complete — OCR paused` once,
  the widget must stay on screen with its verdict, and closing the window must
  still retire it (up to ~20 s later, two liveness checks): the widget then says
  `recruit window gone — last read` for 4 s and clears entirely. A widget that
  blanks at `done`, or a status that never reaches it on a fully-read window,
  means the on-screen status set (`live` + `done`) or `capture_complete`
  disagrees with what the reader produced; a widget still up more than a few
  seconds after the log says `window gone` means the linger is not running out.
  **Hover still corrects a wrong read while `done`**: park the cursor on a cell
  the module matched WRONG and confirm the tooltip replaces it — the detect is
  what paused, not the hover. The re-read of an already-matched cell is capped
  per cell (`HoverBudget`, 3 per capture), so the correction has to land within
  the first few ticks of the hover; moving off the cell and back does NOT refill
  it, and neither does a retire the module restored from — the budget rides
  along with the confirmations in the retained slot, so a spent cell stays spent
  across a retire and re-detect of the same panel. Only a genuinely new window
  refills it.
- **Merc hover, the occluded panel** — **historical (superseded 2026-11-13,
  POE-390)** (added after the 2026-08-25 smoke, where
  hovering a cell retired the capture two ticks later and the cell flipped back
  to `✕`): with a recruit window open, park the cursor on a support cell for at
  least 5 s so the game tooltip covers the panel, then move off it. The log must
  say `panel occluded (cursor over it) — holding the capture` ONCE per hover and
  must NOT say `window gone`, and the cell must still read `✓` after the tooltip
  closes. A `window gone` under the cursor means the panel rect
  (`geometry.rs`'s `panel_bounds`, stored on the session at detect) is wrong or
  is not being consulted by `miss_kind`. The hold is CONTINUOUS occlusion, not a
  budget that resets per miss: park the cursor on TAKE ITEM and close the window
  with it. Retire lands at the 15 s cap rounded UP to the next detect tick, plus
  one more tick for the second miss — **so check which cadence you are in
  first**, because it dominates the number. A window still being read
  re-detects every 2 s while it has reading rounds left (a round-spent
  incomplete capture is on the 10 s cadence), so it retires ≈20 s after the
  close; a window whose widget already calls `done`, or a round-spent one, is on
  the 10 s liveness cadence, so it retires ≈40 s after the close (up to 10 s to
  notice, misses at +20 s and +30 s). Time it from the close and compare against
  the cadence you are actually in — a `done` or round-spent window still on
  screen at 60 s, or one with reading rounds left past ~25 s, means
  `OcclusionRun` is clearing its run on a counted miss and each cap is
  restarting the clock. If the capture does retire — the window really
  closed, or the cap fired — the next detect of the SAME panel must log
  `confirmation(s) and its header restored` and bring back both the `✓` and the
  mercenary's name and level; a `confirmations were dropped` line there means
  `same_panel_positive` found no positive evidence, which a tick that read
  neither a level nor two skill names is expected to produce.
- **Merc rematch / fast swap** — **historical (superseded 2026-11-13,
  POE-390)**: with a capture on screen, press REMATCH (or
  close the window and open a different mercenary within ~20 s, before the
  liveness check retires the first). The header must switch to the NEW
  mercenary's name, class and level in one step, and the log must say `recruit
  window replaced`. A header that keeps the previous mercenary's name — or an
  old level under a new name — means the panel-identity gate (`panel_replaced` /
  `fold_header`) is not being consulted before the sticky merge. The gate wants
  POSITIVE evidence (two levels that disagree, or two disjoint skill sets), so
  the inverse check matters too: a tick that merely read the panel badly must
  NOT log `recruit window replaced`, because that log line means the session's
  hover confirmations were just thrown away.
- **Merc capture contract** — **historical (superseded 2026-11-13, POE-390)**
  (POE-278, ADR-025): open a recruit window with some
  support icons the module does not know yet (cells the widget marks `?`) and
  keep it open. `app.log` must say `Merc: read round 1 of 3 — full — …`, then
  at most two more `Merc: read round N of 3 — re-read R rows, C cells, header
  … — …` lines whose R and C count only the rows and cells the earlier rounds
  left unknown, then either `Merc: capture complete — OCR paused (liveness
  every 10 s)` or ONE `Merc: 3 reading rounds spent — still unread: …` line.
  From then on the detect is on the 10 s cadence and no `read round` line comes
  while the window stays open; round lines that keep coming every 2 s over an
  unchanged window mean the budget is not being spent (`run::round_plan`).
  **A tooltip moves nothing**: on a live capture, hover a gem so its tooltip
  covers rows 0–1, then move off. No full-screen locate runs and no `merc:
  placed panel … contradicted by detect …` line appears; the capture holds
  (`Merc: panel occluded (cursor over it) — holding the capture`), and the rows
  are back when the tooltip goes. A contradiction line here is the 2026-09-10
  incident (ADR-025, Context). A column contradiction on a tick nobody asked
  for — a voice-line probe or a live re-detect — logs `MERC_COLUMN_TRUSTED_LINE`
  (`Merc: placed panel column disagrees with the read — trusting the
  placement; Scan now or Recalibrate re-locates (POE-271)`) once per key, not
  once per tick. **Scan now re-reads from round 1**: press it over the same
  window and the next round line is `Merc: read round 1 of 3 — full` again.
- **Game fullscreen on the secondary monitor** (POE-237, item 10 of the POE-223
  smoke list): put PoE fullscreen on a display that is NOT the Windows primary,
  alt-tab into it once so the focus poller resolves it (`app.log` says `game is
  on monitor N at x,y`), then check all three consumers on THAT monitor: the
  temple widget window draws over the game rather than on the primary; a merc
  recruit window is detected and the mercenary widget appears at its saved
  placement; and the Settings "Screen geometry" card reports the second
  display's own resolution. Then drag
  the game to the primary and alt-tab back: one more `game is on monitor` line,
  and the temple window must reappear on the primary within a second — a window
  left behind means the `game-monitor-changed` rebuild is not firing (it is
  `emit_to("main")`, so a bare `listen()` in the layout would never see it).
  Unplug the second display while PoE stays in the foreground and capture must
  NOT stop: one `the game's monitor at x,y is gone — capturing the primary until
  the next alt-tab` line, and OCR keeps running off the primary. Only the one
  line — a repeat every tick means the stored display is not being cleared —
  and the next alt-tab into the game logs a fresh `game is on monitor` line.
- **Two overlapping overlays, which one takes the click** (POE-239): raise two
  registered overlay windows whose hot rects overlap — the temple widget window
  is the whole game monitor, so any other overlay drawing a hot rect over it
  qualifies (the Lab comparator widget is the one that does). `app.log` must
  carry one `overlay
  hot rects overlap:` line per pair per registration. Click inside the overlap:
  the window shown MOST RECENTLY must take it. Bring the older one back — toggle
  it off and on, or let it go from empty to drawing — and the same click must
  switch to it. The inverse matters as much: with both up and neither
  re-shown, let the Lab comparator widget take a price tick with no emptiness
  flip and the click must NOT move to it, because only the false→true EDGE
  restamps `shown_seq`.
- **Hook re-install after a silent removal** (POE-238, item 9 of the POE-223
  smoke list): with the Lab comparator widget open on a gem, make Windows drop the
  `WH_MOUSE_LL` hook — hold a debugger pause of at least 1 s on the app, or
  unplug and replug the mouse — then move the cursor. `app.log` must show
  exactly ONE `overlay hook re-installed (#1 consecutive, silent for N ms)`
  line, and the comparator widget's buttons must work afterwards. `silent for` is the
  age of the newest callback stamp, so it includes time nobody touched the
  mouse and is process uptime while the hook has never fired — it is not a
  measure of how long the hook was gone. A line that KEEPS coming back (about
  every 6 s, not 3 s: the re-install makes the proc stamp once, so one whole
  watchdog period reads alive before the next verdict) has two suspects, in
  this order: (1) the hook proc is chronically exceeding
  `LowLevelHooksTimeout`, so Windows removes each fresh hook as fast as we
  install it — the parked half of POE-238 is the throttle that would fix it,
  and the give-away is that the `#N consecutive` counter keeps climbing;
  (2) the stamp is not landing at all (the re-install "succeeded" onto a proc
  that never runs), which looks identical in the log but leaves the buttons
  dead. No line at all with dead buttons means the watchdog read the cursor as
  still — look for `overlay hook watchdog blind: GetCursorPos failed N time(s)`
  before concluding `hook_is_dead` is wrong. A burst of `overlay hook
  re-install failed` lines is the honest failure: the buttons stay dead until
  one succeeds. All three lines are on the same cadence — the first, then every
  tenth of a run — so a rate of roughly one line per minute in the chronic case
  is the design, not a lost log.
- **The temple reads once per press, and captures nothing between presses**
  (POE-389, replaces item 12 of the POE-223 smoke list and the POE-246 item):
  with the temple module on and the game focused, start an incursion so Alva's
  start line arms it, open the layout panel and press the read key once.
  `app.log` must carry exactly one `Temple: read on press (Alva's start line) — read`
  line (or `— read, unclean`), and no further `Temple:` capture or read line until
  the next press — leave the sheet open for a minute to check. Close the sheet and
  press again: no-match guidance when no other mechanic matches, with the losing
  temple probe publishing nothing (POE-409). Inside The Temple of Atzoatl the
  reason reads `(the temple)`. Repeat with no Client.txt temple context: a matching
  panel must still read, without an invented log reason. Routing and guards:
  [Screen reading](#screen-reading-ggg-policy).
- **The panel and diamond crops land on the real panel** (POE-230): the check the
  fixtures cannot make, because the repository has exactly one full-frame temple
  capture and the bug was a property of a frame's SIZE. With a layout panel open,
  read the Temple page: the corridor line must not carry
  `Door markers unread — corridors fall back to the beam read (…)`, and the room
  must show its corridors from the DIAMOND rather than from the beam fallback —
  all six seals, which is the read POE-230's measured failure got 5 of. Then press **Debug capture** and open the dump:
  `report.json`'s notes must carry `panel — 2 architect block(s), …` on a
  two-architect panel (1 is the POE-230 failure exactly: the old crop cut the
  lower-left block off) and `marker_error` must be absent. Cross-check the rects
  in `app.log`'s `Temple: rois panel […] diamond […] remaining […]` line against
  `panel.png` and `diamond.png` in the dump — a crop that is half a panel is
  visible there and nowhere else. Run it on BOTH machines: the rects are keyed on
  the Entrance anchor now, so a screen whose panel sits at a different offset from
  the capture's right edge is the case that used to fail and the case this proves.

  **The honesty half** (POE-223 follow-up audit): run the game WINDOWED, small
  enough that the panel's crop falls off the capture entirely. The Temple page
  must print `Temple: panel ROI [x, y, w, h] is outside the capture — windowed
  client?` as a YELLOW notice — not as the red "Last error", because the read
  completed and the board is real — and `app.log` must carry it ONCE, not once a
  second and not once per position while the window is dragged. Maximise the game
  again and the notice must go away on the next read. Before this the crop was
  stepped over in silence and the panel simply read as having no architects on it.
- **The temple anchors from the shared screen scale, and writes back to it**
  (POE-234): four reads on one machine.

  1. **Historical (superseded 2026-11-13, POE-389). A cold screen anchors in seconds, with no Debug capture.** Start from a
     fresh install (or press **Recalibrate** in Settings → Screen geometry) so the
     slice is empty, then open a layout panel. The board must be read within a few
     seconds — one pyramid sweep, ~5 s in the release container — and `app.log`
     must NOT show the exhaustive sweep's minutes. Before POE-234 the loop never
     swept at all on the reporting laptop (`detect_cheap` peaked at 0.66 against
     the 0.70 floor) and the only way to a board was the Debug button.
     **Amended 2026-09-11 (POE-275):** the sweep no longer starts on the first
     miss and no longer runs inside the tick. Arm the loop with Re-arm or Alva's
     start line — switching the module on over an already-open panel is the
     start-up-probe residual and stands down unswept on an empty slice. On a
     fresh install the loop then misses three times (~2 s at 650 ms), sweeps off
     the loop while the 650 ms recheck keeps running, and reads on the next tick
     once that tick's capture confirms the swept origin: expect ~2 s plus one
     sweep (~5 s release) plus one tick, and ONE line before
     `Temple: layout panel found …`:
     `Temple: cold sweep (NullSlice, attempt 1 of 10) at WxH — N ms, found at
     (x,y) scale s — confirmed on the current frame; release build` (`debug
     build` on a dev build, where the sweep is ~30 s). If the panel is opened
     late, earlier lines ending `found no layout panel` are the cadence working:
     one sweep per three misses after the last one ended, at most 10 per key.
     After a **Recalibrate** the slice is no longer empty (POE-278 leaves a
     capture-derived base with a seeded Entrance origin), so on a client whose
     seed is right the placed recheck anchors by itself: `layout panel found`
     with no cold-sweep line is a pass there, and that landed recheck ends the
     key's null sweeps.
  2. **A remembered scale is used, and said once.** Restart with the panel closed,
     then, under Client.txt temple context (after Alva's start line, or inside
     the temple), open it and press the read key. `app.log` must carry ONE
     `Temple: anchoring on the remembered screen scale (…, ui_scale …) — temple
     scale …, no search` line, not one per second — and none at all when the
     remembered value is the temple's OWN (the line names the cue, and the temple
     does not announce itself back).
  3. **A monitor change re-measures exactly once.** Move the game to another
     display. `app.log` must carry ONE
     `screen is now W×H at X,Y — dropping the remembered scale (was …)` and
     then, on the next read-key press under Client.txt temple context with the
     panel open, one fresh anchor — not a line per press, which is what an
     un-keyed drop produces.
  4. **The card names the temple as the cue.** On a machine whose merc recruit
     window has never been opened, read a temple board and then open Settings →
     Screen geometry. The source row must read `temple Entrance plate` and the
     Verified row `Yes` (not `No — trusted from last session`). This is the half
     that proves the WRITE, and it has one EXPECTED non-failure: an anchor that
     agrees with a `remembered` startup seed inside the acceptance band is
     REFUSED, and the card correctly keeps saying `remembered from a previous
     run` — the temple confirmed the number rather than replacing it. So run this
     read after a Recalibrate, when the slice is empty and there is nothing to
     agree with. A card that stays `remembered` from an EMPTY slice is the real
     failure: `screen_from_anchor` withholds an anchor the capture height does not
     corroborate, so check `app.log` for a
     `temple anchor not corroborated by the capture: unit ratio k=… — the
     measurement was withheld` line before assuming the publish is broken.
- **A one-of-two architect read says so, and the two-block read is right**
  (POE-243): open the layout panel on a board with two architects. No offer
  box's headline may carry `(only architect read)`, and on the PC's
  Armourer's Workshop board (2026-09-03, Quipolatl `upgrade → Armoury` against
  Atmohua `change → Shrine of Empowerment`, standing in a tier-1 room) the advice
  must be the **change → Sanctum of Unity** — that board is pinned as advisor case
  7 at both the suite's constants and the app's own, and `upgrade → Armoury` on
  screen means the PANEL lost Atmohua's block, not that the ranking is wrong. Then
  force a one-of-two read (cover the lower block, or catch a panel the OCR half
  reads): the PICK's box and the Temple page must both mark the headline
  `(only architect read)` rather than showing a forced kill with the confidence of
  a chosen one. The note rides on the pick alone — a box the advisor did not
  choose must not carry it, because the note is a statement about the CHOSEN
  block. Finally press **Debug capture** on a board whose `change` offer
  WRAPS onto a second line and open `ocr-lines.json`: the block must appear in
  `blocks` with its rect and its whole wrapped target, and the engine-order lines
  above it must show which line the grouping attached. A block that stops at the
  wrap is the geometry rule failing, and this file is the only place that is
  visible.
- **The config bar is findable at 1080p and 1440p** (POE-245): press Configure
  in Settings → Overlay Positions → Temple. The whole monitor must dim, and the
  bar must appear next to the widgets with 14 px copy and buttons at least 32 px
  tall. The anchor is the BOUNDING BOX of every widget being arranged, not one
  of them, and config mode arranges only the PLACEABLE widgets — since POE-388
  that is `temple.door` alone, at (40, 300) 190×215. A bar plus the 16 px gap
  fits above it, so on shipped defaults the bar sits ABOVE the door at
  y = 228, centred on it and clamped to the left edge: {0, 228} on 1920×1080
  for the 320×56 bar the suite measures. (This item said BELOW between POE-249
  and POE-388, when `temple.waiting` shipped at y = 16, ABOVE between POE-244
  and POE-249, and BELOW before that, against POE-245's registry where
  `temple.advice` shipped at y = 40. The branch follows whatever is nearest the
  top edge, so a widget added or moved there inverts it again:
  read `configBarAnchor` and the shipped-defaults case in
  `widget-config-bar.test.ts`, not this paragraph.)

  To flip it, drag the door to the top of the monitor (above y = 72) and press
  Configure again: a bar plus the gap no longer fits above it, and the bar
  must sit BELOW the door. Drag it back down and re-enter: ABOVE again. Then
  drag it to the bottom-right corner and re-enter — the bar must stay fully on
  screen, Save included.

  **Owner judgement, not arithmetic**: with the shipped door the bar lands
  above it, flush with the left edge. The numbers are pinned by the test; what
  this item asks is whether that READS as the door's config bar when it is on
  screen over the game. If it reads badly the fix is a product
  decision about the shipped defaults, not a change to `configBarAnchor`.
- **A monitor change that arrives mid-build** (POE-245): with the temple module
  already on in settings, start the app with PoE running on a non-primary
  display but NOT in the foreground, then alt-tab into the game within a couple
  of seconds. The overlay must end up on the game's display. `app.log` carries
  `game is on monitor N at x,y` and then
  `built on a display the game has since left — rebuilding on the one at x,y`;
  it must NOT carry `creation attempt N failed` or
  `giving up until the module is toggled` alongside it, because the correction
  is the driver's own off/on and does not spend the create budget. Before
  POE-245 the notice was discarded — the window was still being built, so
  `built()` was false — and `remember_game_monitor` emits only on a CHANGE, so
  no second notice ever came and the widgets stayed on the primary for the rest
  of the session.

  **Historical open questions (superseded 2026-11-16, POE-409 unarmed routing).** Three reads, in this order:

  1. **The decision read — the one that decides the design.** Open Alva's
     dialogue and the layout panel BEFORE clicking *Enter Incursion*. Does the
     module read the board? Client.txt cannot answer this: the measured file
     shows only that Alva's start line exists, not whether it fires when the
     dialogue opens or when *Enter Incursion* is clicked. If it fires on the
     click, the panel was open while the module was disarmed and this read is
     LOST — and there is **no earlier signal in Client.txt to move to**. The
     owner then picks between the free-running cheap detect POE-242 replaced and
     giving up the decision read. Weak evidence for the good case (the start
     line lands 3–7 s after `[WINDOW] Gained focus`) is not a measurement.
  2. **The post-incursion read.** After the incursion, back in the map, open the
     panel again. Does it read? This one is expected to pass and is measured:
     the incursion instance logs no area change at all, so the arm bought at the
     start survives the whole incursion and `Good job…` extends it.
  3. **The hideout read** (historical (superseded 2026-11-13, POE-389): a hideout press has no temple context and is not read). Open the layout panel from Alva IN THE HIDEOUT, with
     no incursion and no voice line. Does the module read it, or does it need
     Re-arm? If it needs Re-arm, a hideout arm is a follow-up — the premise that
     the panel is only ever opened with an Alva line or the temple area in scope
     is UNVERIFIED (see `temple/trigger.rs`).

- **The offer boxes mirror the panel's blocks, from the screen's left margin**
  (POE-249, replacing POE-244's kill-callout item): open a temple layout panel
  with two architect blocks. TWO boxes must appear in the SCREEN's left margin —
  at one x for the column, no further right than `boardLeft − 16 − the widest
  box`, which is 240 on a 1920×1080 frame at the registry's 300 px; about 900 px
  from the blocks they mirror — box
  `i` level with block `i` in the panel's own order, each carrying the room the
  kill BUILDS and its kind and tier, its value rows, the tier ladder, the temple
  mod and the warning-only market age line. The distance is the design and not a defect: the
  owner asked for the left margin, and the CYAN FRAME on the advisor's pick is
  the whole pointer — there is no arrow and no line. The other box must be
  faint. Check on BOTH machines (1920×1080 laptop and the desktop): a block rect
  is the union of that block's OCR line boxes in capture px and the only step to
  CSS is the window's own scale factor, so a display at anything but 100 % is
  where a missing or doubled conversion shows. Three variants to force:
  a read with no block rect at all puts the first box at the panel crop's top,
  which is correct; a one-of-two read (cover the lower block) must put
  `(only architect read)` on the PICK's headline and nowhere else; and a
  `kill either` board — the advisor names no architect — must give NEITHER box
  a cyan frame. A box
  that cannot be placed clear of a read region is not drawn at all while the
  other still is (ADR-019); two boxes at the same strength is the regression,
  because the overlay then reads as two instructions.
  **Owner judgement, not arithmetic**: whether a cyan frame 900 px from the
  block it points at actually reads as the pointer at a glance, over the game.
  If it does not, the fix is a product decision about where the column sits, not
  a change to `offerStackPlacement`.
- **The offer box explains the number, in each of its six states** (POE-260,
  POE-277, restyled to v5 on 2026-09-10): the box is room-led and shows only
  facts that belong to the read. It is five SECTIONS with a 1 px hairline
  between each pair that is present — header, items, room bonuses, architect,
  market warning — on a `rgb(13 15 20 / 96%)` ground with a 2 px frame on BOTH
  boxes (cyan on the pick, muted otherwise) and no `opacity` anywhere: faint is
  a muted frame and dimmer text, never a transparency. Its two-line header puts
  the room name at 15 px on line 1 with the value at the top right as ONE token
  (`39c` — unit at the same size, no space, no boxed letters), and `kind ·
  tier N` on line 2 with the completeness chip or `per run` at the right, and a
  muted ` · est.` after either where any term was guessed. There is no scale,
  rating or reason line.

  1. **Priced.** Open a panel on a board with a chest-unique line — Conduit of
     Lightning, Crucible of Flame, Defense Research Lab, Glittering Halls,
     Hybridisation Chamber, Museum of Artefacts, Sanctum of Immortality or
     Toxic Grove (the eight 3.30 chest rooms, [GAME-FACTS.md](GAME-FACTS.md)).
     The sale row is 18 px of TEXT with no icon and no placeholder glyph. Under
     it, one unique cell per pool item: 39 px of art with its price centred
     UNDER it. At most three drivers are drawn, the sale row included
     (`FULL_DRIVER_ROWS`; `view.ts` `offerBoxes`, `offerFold`), and the rest
     fold: Glittering Halls' four uniques fold only the fourth when the sale
     row is absent, and fold two when a sale row is drawn. Vial cells, the `+`
     between unique and vial and the `→` upgraded cell were removed in 3.30.0
     (POE-366). With a known Cradle of Creation plate on the board, a tier-3
     chest cell carries `(+Nc)` on its caption line; a scaled or fallback box
     never does (`view.ts` `cradleBracket`; POE-370). The per-row provenance
     letters and the per-run counts stay in the view data, not on the box.
     Unique names are NOT printed — the icon is the identity and `alt` stays
     on the `<img>` as the accessibility attribute; the `?` fallback carries
     none; sale keeps its text. The row kinds are the two `ROW_KINDS`, sale and
     unique (`overlay-geometry.ts`).
     A unique drop below 5% per run carries its rate as a caption under the
     price (`view.ts`).
     Room bonuses are a 31 px row: the `Room bonuses` label INLINE at the left,
     then `+4/8/12%` over `rarity` (`view.ts` `BONUS_WORDS`), centred in what
     is left of the row — rungs at 15 px, with the room's own tier lit and the
     other two at .42 — and the unscaled chaos the rate is worth at the row's
     far right. The `quant` cell was removed in 3.30.0 (POE-369).
     **The ladders never shrink and the amount is what gives way.** A rung the
     row cannot fit would be clipped mid-figure, so the cells are fixed-width
     and the chaos amount is DROPPED instead — the box already carries what the
     rates are worth inside the value at the top right. The rule is the RUNG
     WIDTH and not a measured width (a box that read its own `offsetWidth`
     would re-measure on every read): the amount goes when any rung passes the
     width the stated ladders reach — two digits at tier 1 or 2, three at
     tier 3.
     A `?` icon means the server's `/api/icon/temple/<name>` did not answer for
     that poe.ninja name; check one by hand before assuming the row is wrong.
     Locus of Corruption has no chest unique: its altar corrupts the
     Sacrificial Garb the player brings into Shadowstitch.
     The cell prices are the ITEM's, not the term's: `Story of the Vaal 68c` is
     right and `17c` is the bug. The architect section is the architect's name
     only, uncoloured, from `OfferBox.architect`, on every full box with a
     non-blank read (`TempleOfferBoxes.svelte`). The `Temple mod: <name>` line,
     its `(30c)` price, its green/red verdict colour and the `Appears on:` slot
     chips were removed in 3.30.0 (POE-367). The market age line is present
     only for unavailable/stale prices; fresh prices omit it and its hairline
     with it.

  2. **Content.** Open Locus of Corruption, Cradle of Creation, Doryani's
     Institute or Temple Nexus. A resolved content line keeps one item row in
     every value state, including fallback: the right-hand content sentence,
     with no `+`, arrow or upgraded cell; the drops-nothing note yields to the
     content cell, while Temple Nexus and Shrine of Unmaking keep their
     `estimated — its worth is what it does, not what it drops` line under the
     row (`view.ts`). The content cell is right-aligned, 13 px, and clamped to
     two lines; the row uses the same 57 px budget.

  3. **Partial.** An item with no market price keeps its 39 px icon cell and
     prints `no price` at 11 px muted under it, never `0c` and never a missing
     cell. The header's second line carries the `floor · N unpriced` chip in
     place of `per run`. The remaining bonus, architect and
     warning-age rows follow their fixed slots when present.

  4. **Fallback.** Start the app with no network (or point its server URL at
     nothing) and open a panel. With no usable market, the value reads
     the rung's chaos, marked ` · est.` (the grade letter was removed in
     3.30.0 (POE-368); `view.ts` `offerValueText`); the ` · est.` is the only
     provenance mark and fires on every fallback value, cold or live
     (`view.ts`). **A chest line with no drop terms has no item row**; a resolved
     content line keeps its content row, including on fallback. The warning age line reads `prices unavailable — base
     values`. If the line carries tier facts, the ladder still explains them;
     otherwise the bonus label is used, full width. No chaos figure or
     market-backed recommendation is invented. Flip DEBUG/PROD on a priced
     board: the Reader row must switch to `prices unavailable — base values`,
     while the standing boxes keep their own value and warning age line until
     the next read. Fresh boxes have no age line at all.

  5. **Stale.** Leave the app against a server whose temple recompute has
     stopped for over two hours, or watch a live board cross that boundary. A
     cold read keeps the fallback wording above. A live-priced read that ages
     on the clock keeps its chaos figure and reads
     `prices stale (<N> h)` without the `— base values` suffix; that suffix
     means the numbers were already valued from the cold branch. The yellow
     dotted mark follows the value token. Staleness adds the warning age row and
     the hairline above it; fresh prices have neither. The clock-aged line must
     change without a republish; `prices 1 h old` becoming `prices stale (2 h)`
     is the smoke check.

  6. **Compact.** Run windowed at roughly 720 px tall, or find a board whose
     first block sits low. When the pair cannot fit, both boxes collapse
     together. The two-line header and its hairline stay, the lower explanation
     becomes a strip of 26 px icons (up from a 20 px that was neither 39 nor 26
     and shimmered for it), and a warning-only market foot line follows it
     behind its own rule; a fresh compact box ends at the strip. One full box
     beside one compact box is the regression. The pair clearance is
     `FULL_PAIR_CSS` 588 (`overlay-geometry.ts`).

  **Measured heights.** Every row is a fixed `height` (or `line-height`) plus a
  stated `margin-top`; the component's stylesheet names both on each rule and
  `overlay-geometry.test.ts` restates the table. The tallest full box, the
  chest WARN form, sums to `FULL_BOX_MAX_CSS` (`overlay-geometry.ts`):
  frame `2 × 2 = 4` + padding `2 × 10 = 20` + header `26 + 15 = 41` + four
  hairlines `4 × (6 + 1 + 6) = 52` + sale 18 + items `8 + 69 = 77` + fold
  `3 + 13 = 16` + room bonuses `18 + 13 = 31` + architect 18 + market line 13
  = **290 px**. The instrumental WARN form (Temple Nexus, content row and a
  two-line note in place of sale, items and fold) is 277. Omitted sections
  remove their own rows AND the hairline that would have preceded them.
  Compact is `4 + 20 + 41 + 13 + 26 = **104 px**` fresh and **130 px** with
  the warning line behind its own rule.

  `FULL_BOX_MAX_CSS` 290 sits under the MEASURED `DIAGONAL_BUDGET_CSS` at
  316 px (on the committed 1920×1080 frame a 316 px box sits flush under
  plate C0's crop), leaving 26 px spare. `FULL_BOX_BUDGET_CSS = 316 + 7` is
  unchanged. The two-box full clearance is `FULL_PAIR_CSS = 290×2 + 8 = 588
  px`. The constants describe the WARN form, where the age line is present.
  **A further row costs content**, not headroom.


  **And the blink must be gone.** Watch either box for three unbroken minutes on
  a live board. Fresh prices have no age row; crossing the warning boundary
  adds the row once, and later text changes must not remeasure it. A flicker on
  the minute means something text-shaped is back in `offerBoxSignature`. ONE
  field left it with v5: `pick` (both frames are 2 px, so the pick buys no
  height). The signature carries `unique<N>`, caption and bracket presence,
  and architect presence (`view.ts` `offerBoxSignature`).

  **Owner judgement, not arithmetic**: whether the box is still readable at arm's
  length over a game with the larger icons and the architect line, and
  whether the pick's cyan frame still wins the eye against them. If it does
  not, the fix is a product decision about what the box drops, not a change to
  the geometry.
- **The vials-per-run knob items were removed in 3.30.0** (POE-366: no vial
  term, no Vials-per-run knob).
- **The value table sorts, and a re-sort moves nothing else** (POE-263): on a
  profile that has never set the sort (or after clearing the
  `templeValueTableSort` pref), the Temple page's table must OPEN with the biggest tier-3 total first — the default sort. Click **Tier 3**: the order flips to cheapest first and the
  header's arrow with it. Click **Room line**: A→Z, and the arrow moves to that
  header — not the direction that was on Tier 3. Only Room line and Tier 3
  sort (`values.ts` `ValueSortKey`; a stored `grade:*` sort loads as
  `DEFAULT_VALUE_SORT`; the Grade column and its sort were removed in 3.30.0 (POE-368)).
  Reach both headers by TAB alone and fire one with Enter; a screen reader
  must announce the sorted column as ascending or descending. Then close the app,
  reopen it, and the table must come back on the sort you left it on. **Nothing a
  sort does may change a number**: note the top row's tier-3 cell before the first
  click and check it is the same figure, with the same provenance letter, after
  the second.
- **Tiers 1-2 collapse, and a hand-priced hidden tier is still visible**
  (POE-263): on a profile with no stored `templeValueTableTiers` pick the table
  opens with **Tiers 1-2** ticked; a stored collapsed pick is kept. Clear it and the table
  must be two columns (Room line, Tier 3) and the BOX must be narrower
  than the card rather than stretched across it; the cleared pick must survive a
  restart like the sort. Tick it again and the two columns reappear. Then pick **Custom**,
  type a number into a tier-1 cell, and collapse the tiers again: the row's
  tier-3 cell must carry a small `•` after its provenance letter, and hovering
  it must read `tier 1: <your number> c, tier 2: —`. A missing dot is the
  regression this item exists for — a number the player typed that the app then
  shows nowhere.
- **An edit does not move the row out from under the cursor** (POE-263): under
  **Custom** with the table sorted on Tier 3, click into a tier-3 cell in the
  middle of the list, type a large number — 9999 — and press **Enter while
  staying in the cell** (this fires `change` → `onedit` → the write echo arrives
  with the new total). The row must stay where it is. Then **Tab out**: on the
  next snapshot (≤ 3 s) the row must jump to the top. A row that climbs before
  you leave the cell, or that never jumps once you have, means the held order is
  being re-derived on the wrong signal. In the same pass, mistype a cell
  (`abc`), leave it, and click a header: the red mark and its reason must still
  be on THAT cell and no other.
- **The read prompt, per mechanic** (POE-388): with the game focused, trigger
  each mechanic once — Alva's start line (or entering the temple), an Izaro kill
  or a Divine Font opening, and a mercenary Inspect line. Mercenary must
  show a compact notice at the TOP CENTRE (or wherever it was dragged), with
  “Mercenary detected” above “Press <key> to read” and the bound key as chips.
  Incursion and Divine Font arms must show no prompt
  ([Overlay types](#overlay-types)), yet pressing the read key at the Temple
  sheet or Font must still read it. Rebind the read key and
  the shown text must follow. A completed Mercenary read or a zone change
  must take it down. Then take a debug frame dump while the
  prompt is up: the prompt must be ABSENT from the dumped frame (it is in
  `EXCLUDED_WHILE_GRABBING`). No capture may happen until the read key is
  pressed.
- **Historical detect-loop check: any other Alva line ends the cycle** (POE-249).
  Current Temple behavior is specified in [Temple lifecycle](TEMPLE-LIFECYCLE.md).
  In the retired loop, with the prompt up, let Alva
  say anything else — `Good job.` at the end of the run is the ordinary case.
  `app.log` must carry `Temple: cycle ended — Alva spoke again` (or
  `— the zone changed` when a portal or a death got there first) and the prompt
  must go down. The room widget goes down on the same line only if it is stamped
  AFTER the read (`Temple: advice cleared — Alva spoke again (the room widget is
  down)`): the line that ARMED a read is spoken seconds before it, and
  `trigger::advice_end` refuses to clear on that one, which is deliberate and
  not a missed clear.
- **Historical (superseded 2026-11-13, POE-389). A sheet reopened in the same room is not re-read** (POE-249; re-targeted at
  the temple run 2026-09-07 by WI-1's fix round — see the note under it, which is
  why this is no longer a map-side item): run **The Temple of Atzoatl**, stand in
  one room and open the layout sheet; let it read; close it; then open it again
  **without walking anywhere and without pressing Re-arm**. `app.log` must say
  `Temple: layout panel back — same board, no read` and must NOT say
  `Temple: layout panel found …` — the two branches are exclusive, and the reopen
  taking the second one means the board identity did not match. Since POE-282 a
  walk to another room between the two opens also answers `Temple: layout panel
  back — same board, no read` on a board read clean or out of rounds, and
  `Temple: board locked — the sheet changed, no read (Re-arm reads it again)`
  beside it (at most one per 10 s); Re-arm is what reads the new room.
  The corroborating half is the Temple page's `last read <time>`, which must NOT
  advance. Do NOT use the `Temple: rois …` line for this: it prints once per
  DISTINCT value, so a re-read at the same origin and scale prints nothing
  either way. A static reopen that keeps taking the `found` branch has two
  causes, in this order: the board read UNCLEAN and still owes a round
  (`slice::unclean`, `RETRIES`; the read line's `round N of 3: …` names which
  round it is and what it re-read) — check the unreadable-region item below
  first —
  or the placed-origin recheck falls below the floor and an Alva-announced board
  spends its one fallback. If that sweep lands elsewhere, check the exact
  contradiction and geometry-notice lines and the fallback read before using
  `temple_debug_capture`; the normal placed path has no moving-origin budget.
  **Amended 2026-09-11 (POE-275):** the second cause no longer reads that way. A
  placed miss sweeps only under Re-arm, once per key (since 602af3c), and this
  item runs without Re-arm; a null or unplaced slice sweeps off the loop on its
  third consecutive clean miss, then every three misses after the previous
  sweep ended, at most 10 per key, and a landed recheck ends that key's null
  sweeps. So between the two opens there is normally no
  `Temple: cold sweep …` line at all. If one appears and says `found at (x,y) …
  confirmed on the current frame`, check it and any contradiction and
  geometry-notice lines before using `temple_debug_capture`.
  **Why the temple and not a map** (WI-1): map-side, the close COMPLETES the
  cycle — `capture stood down — the sheet was read and closed` — and the loop
  stops capturing, so a reopen is not sighted at all and there is no line to
  check. That is WI-1's accepted cost, not a defect. Nor does Re-arm turn it back
  into this item: Re-arm bumps `temple_rearm`, which is half the board key, so
  the gate answers `Read` and the reopen logs `Temple: layout panel found …`
  every time. Inside the temple the sheet is the run's navigation aid, so
  `ArmReason::TempleArea` is carved out of the completed cycle
  (`trigger::ArmState::complete_cycle`) and the arm survives the close — which is
  what makes the reshow branch reachable here and nowhere else.
- **Historical (superseded 2026-11-13, POE-389). The sheet-bound overlays go within one tick** (POE-249): with a board on
  screen, close the layout sheet and time it. The offer boxes and the
  leave-the-map banner must be gone within one cheap tick — 650 ms; there is no
  backoff since 2026-09-06, a machine that cannot hold 650 ms simply runs at
  tick + 650 ms per detect — and `Temple: layout panel gone` must be in
  the log on that SAME tick, followed by `Temple: capture stood down — the sheet
  was read and closed` on the next loop iteration (WI-1); the ROOM WIDGET must
  STAY through both. The hide never depended
  on `RETIRE_AFTER`: `miss` published `panel_not_visible` on the first clean miss
  at 2 as well. What 1 buys is the log line, `LoopState::live` and the arm gate
  agreeing with the screen, so a `layout panel gone` that lands a tick late is
  `RETIRE_AFTER` back at 2. A room widget that goes with the boxes is the POE-248
  regression and is checked in its own item below.
  **Amended 2026-09-11 (POE-275, owner): within TWO ticks.** `RETIRE_AFTER` is 2
  and the first clean miss over a live sheet publishes nothing (`run::miss_publish`),
  so the offer boxes and the banner must be gone within two cheap ticks — 1.3 s
  at the cadence — and `Temple: layout panel gone` lands on that second tick,
  followed by the stand-down line on the next iteration; the room widget stays
  through all of it. The paragraph above is the history of one. Two failures
  now: boxes gone on the FIRST tick after the close is the held miss publishing
  `NoPanel` again (or `RETIRE_AFTER` back at 1); boxes still up after the second
  is the retire not publishing.
- **Historical (superseded 2026-11-13, POE-389). An unreadable region costs at most two more rounds, and those re-read only
  it** (POE-249; partial rounds added 2026-09-07 by WI-2): open the
  sheet and keep it open for the whole check — the retries run while the sheet is
  on screen, which is what `LoopState::live` keeps the loop armed for (WI-1); a
  sheet closed after the first read ends the cycle instead. Open it with a plate
  covered — parking the cursor over one so the game's own
  tooltip is on it as the sheet opens is the reliable way. The Temple page's
  `last read <time>` may advance at most THREE times in total (the read plus
  `RETRIES` = 2) and must then stop while the sheet stays open, with the
  unreadable region's last clean value kept rather than replaced
  (`slice::merge_reads`). A `last read` that keeps advancing every tick means the
  budget is not being spent or the board identity is changing under it. A region
  the app reports as CLIPPED (the windowed-client case in the POE-230 item
  above) is exempt and buys no rounds at all — it cannot improve.
  **What `app.log` must say per round** (WI-2): each `Temple: read timings …`
  line ends `round N of 3: <what it read>; clean | unclean, N retries left`. The
  first is `round 1 of 3: full`; the second and third must NAME the regions and
  nothing else — with one plate covered, `round 2 of 3: re-read 1 plate`. The
  stage timings on those same lines are the corroboration and the whole point of
  the change: a `re-read 1 plate` round whose `plates` stage is as long as round
  1's, or whose `text ocr` is non-zero when the round did not name a text
  region, means the plan is not being executed. `full` on a RETRY is not itself
  a fault: `slice::ReadPlan::describe` prints `full` whenever the plan equals
  `ReadPlan::full()`, so a round 1 that read nothing usable — a half-drawn panel
  — legitimately plans and prints `full` again on round 2. What points at a real
  fault is a `full` retry whose round-1 line showed SOME clean regions: that is
  `run::kept_for` having dropped the kept reading, so check for `anchor origin
  keeps moving` beside it, which is the geometry case and is the item below, not
  this one.
  `round … : nothing left to re-read` is not expected in ordinary play: it means
  the round was bought by a region whose crop then fell off the capture, and it
  costs one anchor resolve and no OCR.
- **The valuation is CACHED across a session** (POE-257 WI-3): the read line's
  `valuation N ms (cached | computed)` field is the whole check, and it needs a
  session rather than one read. Open a sheet, let it read, then take two or three
  more incursions and read the field on every `Temple: read timings …` line in
  `app.log`. The FIRST read of a session may say `(computed)` — nothing has been
  built yet — and so may the first read after the five-minute market poll lands a
  new payload or after you switch Default/Custom on the Temple page, because each
  of those moves an input the table is keyed on. **Every other read of the session
  must say `(cached)`, at a single-digit ms.** A three-digit `(computed)` on a read
  that follows an unchanged one is the regression this item exists for: it means
  the `preset::ValuationKey` carries something that moves per read rather than per
  input, so the lookup can never hit. Report it with the TWO read lines — the one
  before and the one that recomputed — because which read it follows is what names
  the input. A single-digit `(computed)` is not this bug and not worth a report;
  that is a cold-market table, which is cheap to build.
- **Historical (superseded 2026-11-13, POE-389). No cold-sweep line on the placed path** (POE-269): with the Temple panel
  open and the placed Entrance origin valid, the normal tick is one windowed
  NCC recheck and must not log a cold sweep. If an Alva-announced below-floor
  miss uses the one fallback and it lands elsewhere, `app.log` must contain the
  exact contradiction line `temple: placed origin (x,y) contradicted by sweep
  (x',y')` and the named geometry notice; the origin is remembered after the
  successful read. A panel-not-open miss has the existing no-panel path.
  **Amended 2026-09-11 (POE-275):** an Alva-announced miss buys no sweep (since
  602af3c); only a Re-arm miss does, once per key, off the loop, and it writes
  ONE `Temple: cold sweep (PlacedMiss) at WxH — N ms, …; release build` line
  when it ends. To exercise the contradiction line, press Re-arm with the
  placement wrong; the sweep's find is read only after the next capture confirms
  it, and the contradiction and geometry-notice lines follow that line. On a
  screen whose Entrance origin is only SEEDED (never anchored — e.g. after a
  Recalibrate) the misses before the panel opens are null-slice misses, so
  `Temple: cold sweep (NullSlice, attempt k of 10) … found no layout panel` or
  `… cancelled by recheck` lines BEFORE the sheet opens are expected; once the
  placed recheck anchors, that key logs no further cold sweep.
- **Nothing is drawn over what the module reads** (POE-244, widened in POE-249)
  — the check the
  static gates cannot reach, because the failure is the app reading its own
  overlay back as game pixels. With the offer boxes and the door diamond both on
  screen over a live panel, press **Debug capture** in the Temple page and open
  the dump: the capture is a real screen grab, so the overlay is IN it (a
  window in `capture.rs`'s `EXCLUDED_WHILE_GRABBING` is the one exception — the
  merc item below is its check). Then
  compare `report.json` against a dump taken with the temple module's overlay
  toggled off on the same board — the room title, both architect blocks, the
  incursion count, `current`, `doors` and `unknownRooms` must be identical. Any
  difference is a surface sitting on a crop, and the first suspects are an offer
  box and a room widget the user has dragged onto a plate. The READ PROMPT is
  not on this list: its window is excluded from every grab (POE-388, ADR-023).
  `avoidRects` cannot protect the room widget —
  once the user places the widget it goes where they put it — so a difference
  that only appears after a drag is the user's placement and not a defect.
- **The merc widget is OUT of the reader's grab and IN the player's screenshot**
  (ADR-023, 2026-09-07): park the widget over the recruit rows (Settings →
  Overlay Positions), open a recruit window, and with the widget up press
  **Debug capture** on the Mercenaries page. In the dump's `screen.png` the
  widget's rectangle (`Settings.widgets["mercenary.verdict"]`) must show game
  pixels only — not the widget, and not a black box. `app.log` must carry
  `capture: overlay 'mercenary' is excluded from each grab while it is taken`
  once for the session and never `… — the merc widget is IN every grab`. Then
  take an ordinary screenshot with the widget up: the widget must be in it. A
  pass on the PC is dump `merc-debug/1788782245765`. Triage: widget in the dump
  and no `capture:` line at all — the guard never ran, the window was not
  built or the module was off when the grab happened; widget in the dump and
  the IN-every-grab line — the OS refused the affinity (older than Windows 10
  2004, or a window style the call rejects) and the fix is in `capture.rs`,
  not in placement; a black box — the grab path blanks instead of omitting,
  which is not xcap's GDI path and means the read is polluted regardless;
  widget missing from screenshots — the clear half is failing, look at the
  guard's `Drop`.
- **The room widget says `reading…` while a read runs** (POE-276): under
  Client.txt temple context (after Alva's start line, or inside the temple),
  open a sheet and press the read key — while that pressed read runs the door widget must show a muted `reading…` with a beating dot,
  then the room. Historical (superseded 2026-11-13, POE-389) from here to the
  end of this item: Once the board is locked (a clean read or all retry rounds
  finished), walk to the next room and open the sheet: the locked board
  re-shows with no read and no line (POE-282). Press **Re-arm**, then open the
  sheet: the old room must stay drawn with the line under it while the new
  read runs, and its name and shape must not move.
  Then a board that needs a retry round (open the sheet with a plate covered,
  as in the unreadable-region item above; the read line says `round 2 of 3`)
  shows the verdict without the line coming back (owner, 2026-09-11).
- **The room widget survives the incursion, and the stand-down** (POE-244,
  POE-246's arming, rewritten in POE-248): with the panel open and a room read,
  note the outline, the green open and red closed seals, the purple suggested
  seal (and the faint one beside it, when there is a second door), and both cyan
  kill glyphs, then click *Enter Incursion*. Every one of them must STAY for the
  whole timed run — the layout panel and the game's own diamond are gone by then, and
  this widget is the only surface left.
  Historical (superseded 2026-11-13, POE-389; no stand-down line exists now, the
  widget must stay until the advice-cleared line below):
  **And they must still be there after `Temple: capture stood down` appears in
  `app.log`**, which is the POE-248 half. Since 2026-09-07 (WI-1) that line
  arrives on the tick the sheet closes — `— the sheet was read and closed` — which
  is the moment the player steps through the door, so this check now happens at
  the START of the run rather than minutes into it. (Before WI-1 it landed
  roughly two minutes later, mid-incursion, in the live session that produced this
  item: `12:32:10 capture armed by the panel on screen` … `12:39:05 capture stood
  down`, widget gone.) The capture stopping is a statement about whether anything
  is LOOKING; the incursion is not over because of it, and WI-1 makes the gap
  between the two longer rather than shorter. What DOES take the widget down is a zone change, the next Alva voice
  line after the read, a new read, or the module switch — look for
  `Temple: advice cleared — <reason>` in `app.log` and check the widget went at
  that line and no earlier.
  The shape alone is not a pass, either: an earlier review found the widget
  drawing a room with **no purple seal and no kill**, because the capture loop's
  retire dropped `advice`.
- **The widget is the room, in the game's orientation** (POE-244, reshaped in
  POE-248): with the panel open, hold the widget beside the game's own diamond.
  The two must be the same shape at the same rotation — a RECTANGLE, wider along
  one isometric axis than the other, with its two long walls carrying two doors
  each and its two short walls one each. Green where the game draws green, RED
  where the game draws red — the colours are the game's own semantics, and a
  widget missing its closed seals is the first POE-248 build rather than this
  one. The one corridor drawn nowhere is the kind nothing settled, which
  `doorWarning()` says in words instead. The advisor's door is the bigger purple
  seal, and the cyan glyph sits on the same spot inside the room as the chosen
  architect's icon does in the game's own diamond — top-right for an upgrade,
  bottom-left for a change.
  The Rust side pins the geometry against the committed crops through the
  shipped detector (`the_committed_crops_land_within_seven_px_of_the_room_wall`,
  worst measured case 6.40 px on a 200 px rect), so what this check adds is the
  two things a fixture cannot see: that the OUTLINE reads as the same shape at
  widget size, and that the seals still look like holes in its walls. A widget
  rotated as a whole means `AXIS_X` / `AXIS_Y` were re-fitted; a widget that
  looks SQUARE means `ROOM_ASPECT` was lost and the rhombus is back; seals
  floating off the outline mean something reintroduced the constant ring POE-244
  shipped (the retired `SEAL_RING_FRACTION`), which POE-248 measured as the
  worse fit — rms 5.5 px / max 9.9 px against the rectangle's 3.2 / 6.4 on the
  same detections.
- **The kill glyph is on the right half of the room** (POE-248): with a panel
  open and a kill ranked, compare the widget with the game's own diamond. The
  cyan mark must sit where THAT architect's icon is drawn, and the other half
  must be empty. The half is keyed on the chosen block's own OCR rect — the
  block printed FIRST gets the top-right spot — so the check is: which of the
  two blocks did the advisor pick (the Temple page names it), and is the mark in
  the half the game drew that block's icon in? NO mark at all with a kill ranked
  means the icon spots did not reach the slice: a build from before POE-248, or
  a normalisation that dropped them.
- **A panel with the CHANGE block on top** (POE-248, the falsifier — look for
  one): the positional rule and the one-sample upgrade/change reading disagree
  only there, so it is the board that settles which is right. If the mark lands
  on the block the advisor did NOT pick, the positional rule is wrong and
  `killGlyphs` should key on `kind` instead; record the board either way, because
  one sample is what the current mapping rests on
  (`markers::ARCHITECT_ICON_OFFSET`).
- **A faint purple seal marks the second door** (POE-248): with one key set and
  a kill ranked, the widget carries TWO purple seals — the bright big one is the
  door to open now, the faint smaller one is what a SECOND Stone of Passage would
  buy. Check it against the Temple page, which prints the same answer in words
  under the top recommendation (`second stone: <edge>`): it must name the faint
  seal's corridor and not one of the `open …` doors above it, and that corridor
  must be one the game draws SHUT (opening an open door buys nothing).
  **No faint seal at `keys = 2`**: set the keys control to 2 and the faint seal
  must go, because with two stones in hand there is nothing conditional left —
  the advisor's own answer IS the two-key one. Usually that means a second BRIGHT
  seal appears; on a board where RU declines the second key it stays one bright
  seal and the Temple page says so in the reasons (`RU: …`). Either way, no faint
  one. Set it back to 1 and the faint seal returns.
  No faint seal at all with ONE key is legal and not automatically a defect: the
  room may have only one corridor worth a key, the pair may buy a merge the first
  door already bought, every pair may be RV-excluded, or RU may have declined the
  second key outright — the Temple page's reasons for the top recommendation are
  where to look before filing it.
- **The recommended exit carries the next room's name** (POE-261): with a kill
  ranked and a door to open, the bright purple seal has the name of the room
  behind it beside it, level with the mark and running INWARD across the shape —
  and nothing else on the widget is labelled, the faint seal included. Check the
  name against the Temple page's own plate for that corridor's far end: it must
  be that plate's name at the tier the page shows, not the line's tier-3 room.
  **An unread plate behind the door draws NO name** (`unknown rooms` on the
  Temple page names the slot): a name there would be a guess, and the seal is
  the instruction either way. And the label must not push the shape down or the
  warning line off the box — it is pinned inside the shape's own box and costs
  no height, so a widget that grew taller when the name appeared is the
  regression (its shipped rectangle is what `doorDefaultPlacement` cleared the
  read regions with).
  **The wrapped name has to stay readable, and has to stay out of the way** —
  the half only a build can answer. Force the worst case if the board offers it
  (`Breach Containment Chamber` is the longest name in the vocabulary, and at
  the shipped widget width it wraps to two lines): every word must read against
  the room's own fill and the game behind it, and neither line may sit on top of
  the purple seal it belongs to or on either cyan kill glyph. A name that
  swallows its own mark has replaced the instruction with a caption, and the
  answer is the widget's width or the text's halo, not dropping the label.
- **The unchosen kill is drawn faint** (POE-248): with both architect blocks read,
  the widget carries TWO cyan glyphs — the advisor's at full strength, the other
  block's at about a quarter, at the opposite icon spot and with its OWN shape
  (an up-arrow for an `upgrade`, two-way arrows for a `change`). The pair is what
  orients: one mark alone says which half without saying what the halves are.
  Two marks at the SAME strength is the regression — the widget then reads as two
  instructions.
  **Which is which is the OPACITY and the position, never the shape.** The panel
  can print two blocks of the same kind — `panel.rs`'s own `CASE_1` fixture is two
  `change` offers — and the widget then draws two identical two-way glyphs, one
  bright and one faint. So read the strength, and cross-check the half against the
  block the Temple page names.
  That also bounds a pre-existing 50/50: on a TEXT-ONLY read (no OCR boxes, so
  nothing orders the blocks) the half falls back to the offer's `kind`, and with
  two blocks of the SAME kind that fallback cannot tell them apart — the pair is
  drawn in an order the read did not establish. Record such a board rather than
  filing it; the fix is a rect, not a rule.
  And on a one-block read (`1 of 2 architects read` on the Temple page, POE-243)
  there must be exactly ONE glyph: a second mark there would put a kill on screen
  that was never on the panel.
- **The change glyph reads as two-way, not a bar** (POE-248): on a `change`
  kill, the mark is two opposed arrows with daylight between their shafts —
  about 12 px at the shipped widget width. If it reads as one thick bar the
  shafts or the dark halo have been retuned past what the widget's own size
  supports (`SHAFT` and `.kill-shadow` in `TempleDoorDiamond.svelte`), and an
  `upgrade` mark then looks the same as a `change` one at a glance.
- **The leave-the-map banner clears the panel** (POE-244; **not exercisable while
  R5 is withheld** — `R5_WITHHELD` in `temple/slice.rs`, 2026-09-07): get a `leaveMap`
  verdict with the layout panel open (R5 fires when the temple has what it needs
  from the map). The yellow banner must not overlap the side panel — at 1920×1080
  a centred banner reaches x 1200 and the panel's crop starts at 1131, so it will
  have moved up or left. Verify with the Debug-capture diff below rather than by
  eye: the panel's title and both architect blocks must still read.
- **The Show checkbox reaches the anchored widget** (POE-244, retargeted in
  POE-249): Settings → Overlay Positions → Temple lists both widgets (POE-388
  moved the waiting notice to Read prompt). The offer boxes' row
  (`temple.offers`) shows `placed by the game` where the door diamond shows a
  rectangle, and clearing its Show toggle must take BOTH boxes off the screen
  while leaving the room widget up. A row that is missing, or a toggle that does nothing, is
  the regression: an anchored widget with no switch is the only overlay surface
  the user cannot turn off. A machine that had switched POE-244's CALLOUT off
  sees the boxes ON — that stored row is inert now, `visible` included — and
  that is the intended answer, not a lost setting.
- **Config mode seeds the door widget where it actually sits** (POE-244): open a
  temple and let the widget be placed beside the game's diamond, then leave the
  temple and press Configure in Settings. The red frame must appear where the
  widget has been sitting, not at the shipped default in the top-left, and the
  bar must NOT carry the "shipped default" note. Then restart the app without
  opening a temple and press Configure: the frame is now at the shipped default
  and the bar must say so. Saving in the first case and re-entering a temple must
  leave the widget where it was saved.
- **The door widget ships somewhere sensible on a fresh profile** (POE-244):
  with no stored placement for `temple.door` (a fresh install, or the row deleted
  from `settings.json`), open a panel. The widget must appear below the panel and
  in the game diamond's column, over nothing the module reads. It follows the
  panel while it is unplaced, which is intended; the moment it is dragged and
  saved it stops moving, and THAT is the check — drag it, Save, re-open the
  panel on a different board, and it must stay where it was put.

### Windows smoke — the overlay-widget migration (POE-231/POE-232)

- **Three widget windows, on the game's monitor** (POE-231/POE-232): bring up the `temple`, `lab` and `mercenary` widget windows and verify all three are on the game's monitor.
- **Lab widgets, in and out of the lab**: enter and leave a lab; the compass, pathstrip and timer draw in the lab and nowhere outside it, while the comparator draws outside the lab.
- **The Lab Overlays switch and each Show checkbox**: toggle the sidebar's **Lab Overlays** switch (`lab_overlays_enabled`), then each widget's **Show** checkbox in Settings → Overlay Positions; each must change only its own widget or window.
- **Configure widgets, `lab` and `mercenary`**: configure widgets for `lab` and for `mercenary`, dragging and resizing where offered, then Save and Cancel; verify both sessions close cleanly.
- **The comparator's clicks**: click the comparator's buttons, then click one pixel outside their hot rects; the buttons act and the game keeps focus outside them.
- **Merc linger and width**: let the mercenary widget linger after idle and clear, and verify its configured width is respected.
- **Game moved to another monitor**: move the game to another monitor and verify all three widget windows rebuild on the game's monitor.
- **Debug mode force-show**: turn on debug mode and verify it force-shows all three widget windows.
- **The two `border-box` pixel changes**: the merc glyph cells lost 2 px of outer size (24 → 22 px) — check the ✓/?/✕ boxes still align with the rows and no cell clips its glyph; the comparator's table went 582 → 560 px, which is the existing **Lab comparator width, after widget migration** item above.
- **A widget placed low**: drag the mercenary widget near the bottom of the screen and let a tall verdict draw. A content-sized box is clamped by its SHIPPED height, not by what it renders, so report anything running past the screen edge or under the taskbar — the window-level clamp `fit_overlay_height` used to apply is gone.

## Adding an overlay

A new overlay surface is normally a widget in an existing widget window; a new
window of its own needs an owner — a MODULE flag, or a setting, as the `lab`
window has. Add the widget to the registry and its module route, then check
applicable integration points:

- the window label in capabilities;
- nothing: the settings rows and Show/Configure controls are derived from
  `widget-registry.ts` by `overlay-groups.ts`;
- the widget's own content state catch-up for any in-lab visibility rule; the
  Rust focus poller handles only the window's game-focus lifecycle;
- an `/overlay/...` route and state catch-up/reconciliation appropriate to that
  overlay type;
- `set_overlay_clickthrough(label)` — for every overlay, so the hook can repair
  its `WS_EX_TRANSPARENT`;
- `set_overlay_hot_rects` from the window's own page ONLY if it has controls the
  player must be able to click; a display-only overlay declares nothing — and
  its `overlay-click` listener must be `getCurrentWebviewWindow().listen(…)`,
  never a bare `listen()` (see "Overlay types").

Verify desktop Svelte checks/unit tests and Rust tests after overlay changes.
