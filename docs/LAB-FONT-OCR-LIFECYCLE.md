# Lab font OCR lifecycle — panel reads, craft rounds and gem reads

**Status:** current implemented behavior.

**Last verified:** 2026-11-23 (POE-455 gem certainty and tooltip precedence).

**Canonical for:** Lab font OCR, round ledger and gem read transitions.

**Supersedes:** duplicated lifecycle and FontOpened-parity guidance in `desktop/src/lib/README.md`.

The game wording and craft-count semantics live in [Game facts](GAME-FACTS.md#divine-font).
Screen geometry follows [ADR-020](adr/020-one-shared-screen-scale-a-module-corroborates-or-withholds.md)
and [ADR-024](adr/024-module-ocr-positions-are-placed-from-the-screen-slice-not-located.md).
Current Auto/Manual region selection follows [Screen Geometry — Mode](../desktop/src/lib/README.md#ocr-region-mode).
Every read follows [Screen reading (GGG policy)](OVERLAY-GUIDE.md#screen-reading-ggg-policy),
including its capture guards and armed-only font-options exception.

## Reader ownership

Two readers are registered on the read key (`read_hotkey::READERS`):
`LabFontReader` reads the options panel (`lab.font`) and `LabGemReader` reads
the gem-choice screen: the three slot icons (`lab.gem_slots`) and, for the
hovered slot only, the gem tooltip band (`lab.gem`). Client.txt events arm and
disarm their contexts. When the font reader is armed, the router tries the gem
picker reader first and then the font reader, both before client recency; the
font reader wins only when no picker matches and its existing OCR parses an
active options panel. The gem probe matches the title plate plus lit CONFIRM
without OCR. With the gem context armed, a readable tooltip band and the press
cursor on a slot frame, it also accepts the left parts of both or the popup's
left border (`panel_probe::probe_hovered`). A selected gem read may prepare a
missing context under the existing lifecycle fence; losing probes create no
context. There is no lab capture loop.

`lab_scan::LabScanState` holds the state: `read_token_seq` (the one token
issuer, never reset), `font_context` and `gem_context` (the armed tokens, 0 =
unarmed), `font_idle_seq`, `last_gem_read`, the gem vocabulary (tooltip matcher
and icon references) and its generation. A press
captures the token at arm time; every write path re-checks it under the guard
that owns the context (`font_session` for the font, `detected_gems` for gems),
so a press captured before a disarm can never write into a later context.

| Event | Transition |
| --- | --- |
| Final Izaro / LabFinished | Reset the parity counter; arm a fresh font context (session reset, alerts cleared), start its idle timer and the gem vocabulary preload. |
| FontOpened | Increment monotonic `font_opened_seq`; clear the font alerts; arm or disarm the gem context by parity; re-arm the font context when none is armed (portal return). |
| Selected font read, font context armed | Reuse the active options parsed from `lab.font`; replace alerts, bump the idle seq and pass nonempty options to the ledger. |
| Selected gem read | See [Gem read](#gem-read). |
| No font read that saw the panel for ten minutes | The idle timer finalizes the session (seal, send, reset) if its seq is still current. |
| ZoneChanged | Disarm the gem context (clearing comparator gems) and finalize the font context: seal leftover, submit, reset. |
| LabExited | Disarm the font context; nothing is sent. |
| FontClosed | Disarm the gem context, keeping held gems. |

Finalization (`lab::font_context::take_font_upload`) stores `font_context = 0`,
clears the alerts, seals the leftover round, builds the payload and resets the
session under one `font_session` hold, so an expiring timer and a late read
cannot both act. Re-arm opens a new segment; a town trip can produce two
session submissions for one lab run.

## Round ledger

`CraftLedger::observe` owns craft boundaries. Every count is accepted on its
first readable read: the first seeds the session, and a different count after
a new `font_opened_seq` seals the round. A count change with no new event is
ignored, as is an unreadable label; FontOpened alone seals nothing. A missing
count line means the last craft.

The boundary accepts changes in either direction. A garbled first count is
accepted too; `finalize_font_session` drops a ledger total outside 1..=20 and
reports the number of sealed rounds instead. `merge_options` unions the reads of
one round without replacing a known value with a later missing or disagreeing
value. On Seal, `apply_font_frame` moves the buffered options into a round and
opens the new round with this read's options. Finalization seals leftover
options and reports at least the number of sealed rounds as total crafts.

ZoneChanged and idle expiry submit accumulated rounds through
`POST /api/desktop/font-session`.

## Gem read

`font_opened_effect` arms the gem context on an odd per-run FontOpened count
(CRAFT) and disarms it, clearing detected gems and emitting `gems-cleared`, on
an even count (CONFIRM). This is the implemented CRAFT/CONFIRM guess; opening,
closing and reopening the Font can disturb the parity. The font context instead
re-arms on an explicit token, and the craft ledger uses accepted panel counts.

A positively selected gem read reuses or prepares the current gem context, waits
for the existing vocabulary/icon loader, then reads its saved frame (POE-409).
No font session or craft accounting is created by this preparation. Mode, zone,
CONFIRM, close and disable invalidate stale preparation/commits. Ordinary gem
commits preserve the lifecycle fence, so later queued reads remain valid.

The selected frame follows the POE-397 icon/tooltip flow:

1. **Icons.** The three `lab.gem_slots` are cropped, resized to the 48 px
   canonical icon size and matched against the preloaded reference icons of
   both sets (`lab::gem_icons`). The set with the lower joint score (the sum of
   the three slots' best RMSE) is chosen; a frame never mixes sets
   ([Game facts](GAME-FACTS.md#gem-choice-screen)).
2. **Icon-fit gate.** Panel presence is the probe's
   ([Reader ownership](#reader-ownership)). The gate is per slot:
   `ICON_FIT_SLOT_RMSE_MAX` (value and measurements in its doc comment). When
   any slot's best reference is above it, a frame judged on a complete
   reference population has icons that do not fit the references (for example
   a gem with no reference art): each slot's best candidate is logged and all
   three slots are flagged unfit. An unfit slot is never held and keeps any
   earlier read of that slot in the same context, and the hover read below
   still runs. With Dev Tools → "Gem
   band dump" on, the frame and slot crops of the last 8 such presses are
   kept as `lab-debug/gem-gate-N-frame.png` and `gem-gate-N-slotK.png`.
3. **Certain or uncertain.** A slot is certain when its second-best reference
   scores at least `UNCERTAIN_MARGIN` times its best, otherwise uncertain with
   its top 3 candidates. The constant in `lab::gem_icons` owns the numerical
   rule, its Rust sample derivation and its known headroom limit. The margin
   keeps washed siblings and the reported missing-reference sibling match
   from reading certain. While references are `incomplete` (some art
   failed to load, not a 404) every slot is uncertain, and a frame above the
   gate is "icon evidence unavailable", with no candidates: the true gems may
   be the ones that failed. With no references loaded at all the same holds.
   Either way no icon slot is held and the hover read below still runs.
4. **Hover.** Only when the press cursor lies on a slot's drawn frame, the
   `lab.gem` band of the same frame is OCR'd (Lanczos3 2×, then bilinear when
   that yields no candidates) and matched against the tooltip vocabulary; a
   match makes that slot certain with the tooltip's name. A slot a tooltip
   resolved stays resolved across later certain and uncertain icon matches;
   only another tooltip read of that slot can replace it within the same
   context.

`commit_gem_read` stores the read, merged over the context's previous read, in
`last_gem_read` and makes its held names the held gems, only while the
press's token and the vocabulary generation are both still current. A changed
list emits `gems-cleared`, `gem-detected` per name and the status, and is sent
to the server; an unchanged one is only logged. The held names are the certain
names and, while the installed references are complete, each uncertain slot's
best candidate (a flagged pick); the server receives flagged picks like
certain ones. Under incomplete references an uncertain slot holds nothing.
Showing the other candidates is deferred (no design). The flag stays local:
the stored read's uncertain slots go to the read prompt
(`ReadPromptSnapshot.gemUncertain`, set under the commit's guard): it names
them and asks the player to wait for the Font's reveal, then press the read key
again or hover the gem and press. A later read that resolves them, and any arm
or end of the gem context, withdraws the request. The
context stays armed after 3 certain slots, so a hover can still correct one; it
ends on CONFIRM, FontClosed or ZoneChanged.

The vocabulary preload (`lab::gem_vocab`) installs the tooltip matcher as soon
as the dictionary arrives; the icon references follow once their art is in
`<app_data>/gem-art/` (cache first, then `/api/icon/gems/{name}`). Without
them a selected read waits for the loader's icon stage, including when the
tooltip matcher is already installed. Loader failure logs unavailable resources
without recapturing. A lab-mode change bumps the vocabulary generation and
clears an armed context's gems and `last_gem_read`. Held names, certain and
flagged picks alike, use the normal paired-comparator relay for initially armed
and unarmed reads alike.

**Open question:** gem-read start/stop is under discussion with the Operator.
The parity behavior above records the current implementation and resolves no
future choice.

## Code homes

- `desktop/src-tauri/src/lab/watch.rs`: navigation/log handlers.
- `desktop/src-tauri/src/lab/font_reader.rs`: the font reader.
- `desktop/src-tauri/src/lab/gem_reader.rs`: the gem reader and its commit.
- `desktop/src-tauri/src/lab/font_context.rs`: font arm, disarm, read record, finalize and idle timer.
- `desktop/src-tauri/src/lab/gem_icons.rs`: slot icon matching, set choice, icon-fit gate (pure).
- `desktop/src-tauri/src/lab/gem_icon_refs.rs`: reference icons from the dictionary and the gem art.
- `desktop/src-tauri/src/lab/gem_vocab.rs`: vocabulary and icon preload, generation checks.
- `desktop/src-tauri/src/lab/commands.rs`: gem arm/disarm, lab mode, gem submission.
- `desktop/src-tauri/src/lab_scan.rs`: state only.
- `desktop/src-tauri/src/font_session.rs`: effects, buffers, sealing and finalization.
- `desktop/src-tauri/src/font_ledger.rs`: count acceptance and round boundary.
- `desktop/src-tauri/src/font_parser.rs`: panel and count-line interpretation.

Retention of server-side `font_sessions` and `lab_runs`: see [Device data retention](DATA-RETENTION.md).
