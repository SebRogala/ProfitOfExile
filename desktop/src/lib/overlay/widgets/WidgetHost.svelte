<script lang="ts">
	/**
	 * The fullscreen host every module's overlay window renders (POE-225).
	 *
	 * One window per module, the size of the GAME monitor (POE-237), click-through
	 * everywhere; inside it, one absolutely-positioned container per widget the
	 * registry declares for that module. This component owns the placement, the
	 * in-window config mode, the hot-rect declaration and the click routing —
	 * the module's route owns only what each widget DRAWS, through the `content`
	 * snippet.
	 *
	 * Read `docs/OVERLAY-GUIDE.md` first. The guards, and where each is met:
	 *
	 * 1. **Capabilities** — the module id is the window label, and every label
	 *    is in `src-tauri/capabilities/default.json`.
	 * 2/3. **Physical persistence / logical construction** — the WINDOW's
	 *    geometry belongs to `routes/(app)/+layout.svelte`; what this file
	 *    converts is the WIDGETS', through `widget-geometry.ts`, which persists
	 *    physical and lays out in CSS. `window.devicePixelRatio` is not used;
	 *    the window's own `scaleFactor()` is, and until it resolves nothing is
	 *    saved and no rect is claimed.
	 * 4. **Move, not recreate** — a widget moving is a CSS offset changing.
	 *    Config mode never touches the window.
	 * 5. **Settings survival** — the placements live in `Settings.widgets`,
	 *    which is owned by an `AppState` mutex and travels through `from_state`;
	 *    the survival tests are in `settings.rs`.
	 * 6. **Error visibility** — every invoke and every event operation here
	 *    reports through `app_log_from_frontend` as well as the console, because
	 *    a shipped build has no devtools.
	 *
	 * # Config mode is in-window (D2)
	 *
	 * Settings does not open a draggable copy of this window the way it does for
	 * the five per-window overlays. It turns THIS window interactive
	 * (`set_overlay_config_mode`) and emits `widget-config`; the widgets grow a
	 * red frame and drag/resize handles over their real content, and Save writes
	 * every widget of the module at once. WYSIWYG, and one code path rather than
	 * a second window per widget.
	 *
	 * `onMount` is not reliable in an overlay window and cross-window JS state is
	 * not either, so everything below is rune effects and Tauri events.
	 */
	import { setContext, type Snippet } from 'svelte';
	import { invoke } from '@tauri-apps/api/core';
	import { getCurrentWebviewWindow } from '@tauri-apps/api/webviewWindow';
	import { anchoredWidgetsFor, placeableWidgetsFor, type WidgetSpec } from './widget-registry';
	import type { OverlayDefaultGeometry } from '../overlay-defaults';
	import {
		EDGE_CURSORS,
		dragged,
		edgeFor,
		gestureResized,
		placementFor,
		resized,
		seedRect,
		sizeToPersist,
		unstoredDefaults,
		widgetGeometry,
		type HostFrame,
		type HostSize,
		type ResizeEdge,
		type WidgetGeometry,
		type WidgetPlacement,
		type WidgetRect
	} from './widget-geometry';
	import { configExitDecision, type ConfigExitOutcome } from './widget-config-exit';
	import OverlayNotice, { type OverlayNoticeProps } from '../OverlayNotice.svelte';
	import { configBarAnchor } from './widget-config-bar';
	import { useHotRects } from './use-hot-rects';
	import { cssHotPoint } from '../hot-rects';
	import { createWidgetActions, WIDGET_ACTIONS } from './widget-actions';

	let {
		module,
		content,
		anchored,
		defaultsFor
	}: {
		/** The module whose widgets this host draws — also the window label. */
		module: string;
		/**
		 * What each widget draws — called once per placed widget, with the spec
		 * and whether config mode is on.
		 *
		 * The second argument exists because a module's own content rule (the
		 * temple's "is there a board worth drawing") must NOT gate this host:
		 * a host that is not mounted has no `widget-config` listener, so a window
		 * flipped into config mode while the module happens to be drawing nothing
		 * would be interactive with no Save and no Cancel — a permanently
		 * click-eating rectangle over the game. So the module applies its rule
		 * INSIDE the snippet, and uses this flag to draw a placeholder instead of
		 * nothing while the user is arranging widgets.
		 */
		content: Snippet<[WidgetSpec, boolean, number?]>;
		/**
		 * What each GAME-ANCHORED widget draws (POE-244), called once per
		 * anchored entry the registry declares for this module.
		 *
		 * Rendered into a layer the size of the whole window, not into a placed
		 * box, because the host cannot place one of these: where a callout goes
		 * is a function of where the game drew the thing it points at, which only
		 * the module knows. So the module positions its own content, and what the
		 * host contributes is the frame it needs to do that — plus the same
		 * window, the same `data-hot` claim, and the same exclusion from Settings
		 * and from persistence that `anchored` already means.
		 *
		 * NOT rendered in config mode. There is nothing to arrange: an anchored
		 * widget has no frame, no handles and no Save, and drawing it over the
		 * dimmed host next to the red frames would say otherwise.
		 */
		anchored?: Snippet<[WidgetSpec, HostFrame]>;
		/**
		 * A better shipped placement for a widget the user has NOT configured,
		 * or null to use the registry's.
		 *
		 * The registry ships fixed CSS numbers, which is the right answer for a
		 * widget whose default has nothing to do with the game. The temple's door
		 * diamond is the other case: its shipped position is "beside the game's
		 * own diamond and clear of every OCR crop", and where that is depends on
		 * a board this file knows nothing about. So the module may answer, and
		 * the answer is used exactly where `spec.defaults` would have been — for
		 * an unstored widget's position and for what config mode seeds one at.
		 * A widget with a STORED placement is untouched by this: the user's
		 * placement outranks any default, game-anchored or not.
		 *
		 * For a `derivedDefaultOnly` widget a null answer means "not drawn"
		 * outside config mode, not "use the registry's": see `unstoredDefaults`.
		 */
		defaultsFor?: (spec: WidgetSpec, frame: HostFrame) => OverlayDefaultGeometry | null;
	} = $props();

	/** Guard 6's channel — the console alone is unreadable in a shipped build. */
	function log(msg: string): void {
		console.warn(`[widgets] ${module}: ${msg}`);
		invoke('app_log_from_frontend', { msg: `[${module}-widgets] ${msg}` }).catch((e) =>
			console.error('[widgets] app log unreachable:', e)
		);
	}

	const specs = $derived(placeableWidgetsFor(module));
	const anchoredSpecs = $derived(anchoredWidgetsFor(module));

	/**
	 * The window's scale factor, cached.
	 *
	 * Zero until it answers, and every conversion declines while it is: a
	 * placement saved at scale 0 would be the origin, and a hot rect measured at
	 * 0 would be empty.
	 */
	let scaleFactor = $state(0);
	$effect(() => {
		getCurrentWebviewWindow()
			.scaleFactor()
			.then((sf) => {
				scaleFactor = sf;
			})
			.catch((e) => {
				log(`scaleFactor failed, widgets stay at their defaults: ${e}`);
			});
	});

	/** The persisted placements, by widget id. Empty means "nothing configured",
	 *  which is what a fresh install has. */
	let stored = $state<Record<string, WidgetGeometry>>({});

	/**
	 * Whether the first `loadStored` has answered, successfully or not. No widget
	 * is drawn before it: an empty `stored` reads as "nothing configured", so a
	 * configured widget was drawn at its shipped default and then jumped to its
	 * saved place each time the window opened (2026-09-14, the merc strip
	 * appearing on the left and moving right). A failed read still ends the wait —
	 * the defaults are then the real answer.
	 */
	let storedLoaded = $state(false);

	async function loadStored(): Promise<void> {
		try {
			const rows = await invoke<{ id: string; geometry: WidgetGeometry }[]>(
				'get_widget_geometries',
				{ module }
			);
			const next: Record<string, WidgetGeometry> = {};
			for (const row of rows) next[row.id] = row.geometry;
			stored = next;
		} catch (e) {
			log(`could not read the saved placements, using the defaults: ${e}`);
		} finally {
			storedLoaded = true;
		}
	}

	$effect(() => {
		loadStored();
	});

	/**
	 * Re-read the map when Rust says it changed (POE-226).
	 *
	 * Settings' Show checkbox writes through `set_widget_geometry`, and without
	 * this the widget it switched off stayed on screen until the overlay was next
	 * rebuilt — a checkbox that looked like it had done nothing.
	 *
	 * IGNORED IN CONFIG MODE. The draft rectangles are what the user is dragging,
	 * and `loadStored` replacing `stored` under a Save-in-progress would race the
	 * commit that Save is making one widget at a time. Nothing writes the map
	 * from outside a config session anyway except Settings, which does not offer
	 * the checkbox and the arranging window at once.
	 *
	 * Window-scoped, because Rust sends this with `emit_to(module)`.
	 */
	$effect(() => {
		const pending = getCurrentWebviewWindow().listen<{ module: string }>(
			'widget-geometry-changed',
			(event) => {
				if (event.payload.module !== module || configMode) return;
				void loadStored();
			}
		);
		return () => {
			pending.then((unlisten) => unlisten()).catch((e) => log(`unlisten failed: ${e}`));
		};
	});

	/** The host's own box in CSS px — the bounds a drag is clamped to. */
	let host = $state<HostSize>({ width: 0, height: 0 });
	$effect(() => {
		const measure = () => {
			host = { width: window.innerWidth, height: window.innerHeight };
		};
		measure();
		window.addEventListener('resize', measure);
		return () => window.removeEventListener('resize', measure);
	});

	/** What the host can tell a module about the window, for both module hooks. */
	const frame = $derived<HostFrame>({ scaleFactor, host });

	/**
	 * The spec a placement is decided from — the registry's, with the module's
	 * game-anchored default swapped in when it offered one.
	 *
	 * A copy rather than a mutation, and the id is untouched, so everything the
	 * host keys on a spec (the persistence key, the `{#each}` key, the node map)
	 * is the registry's own. The `defaults` field is the only thing that moves,
	 * which keeps the answer inside `placementFor` and `seedRect` rather than
	 * adding a fourth branch to either.
	 *
	 * Null for a `derivedDefaultOnly` widget with nothing stored, outside config
	 * mode, when the module offers no default this frame (`unstoredDefaults`):
	 * the widget is not drawn. `inConfig` is passed explicitly by `enterConfig`,
	 * which seeds before it sets `configMode`.
	 */
	function shipped(spec: WidgetSpec, inConfig: boolean = configMode): WidgetSpec | null {
		// READ ONLY. The remembering is `$effect`'s job below — writing here
		// would be a state write inside `placed`'s derivation.
		const defaults = unstoredDefaults(
			spec,
			defaultsFor?.(spec, frame) ?? null,
			lastDefaults[spec.id],
			{ hasStored: !!stored[spec.id], configMode: inConfig }
		);
		if (!defaults) return null;
		return defaults === spec.defaults ? spec : { ...spec, defaults };
	}

	/**
	 * The last game-anchored default each widget was actually offered.
	 *
	 * Config mode is the reason (POE-241 + POE-244 review). A widget-config
	 * session raises this window without starting the module's work, so there is
	 * no board while the user is arranging — `defaultsFor` answers null, and
	 * `seedRect` would open an unconfigured widget at the REGISTRY's number
	 * while in play it sits beside the game's own diamond. Save then persists
	 * the frame the user dragged from a position the widget has never been in.
	 *
	 * Remembering the last answer fixes the ordinary case: the user has been in
	 * a temple this session, so the seed is where the widget has actually been.
	 * When there has been NO board yet the registry number is still the seed,
	 * and the bar says so rather than pretending — `seededFromRegistry` below.
	 *
	 * `$state`, and written by the effect under it rather than by `shipped`.
	 * Both halves are needed: `seededFromRegistry` is a `$derived` that reads
	 * this map, and a plain object would leave that derivation untracked — the
	 * bar would keep its "shipped default" note for a whole config session after
	 * the memory had filled. Writing it from `shipped` instead is what forces
	 * the effect, because `shipped` runs inside `placed`'s derivation and Svelte
	 * refuses a state write there.
	 */
	let lastDefaults = $state<Record<string, OverlayDefaultGeometry>>({});

	/**
	 * Remember whatever the module offered this frame.
	 *
	 * An effect and not a derivation: what is wanted is the LAST non-null
	 * answer, which is history rather than a function of the current inputs —
	 * the module stops answering the moment the board goes, and that is exactly
	 * when the memory has to survive.
	 *
	 * It cannot loop: the effect reads `specs`, `defaultsFor` and `frame`, and
	 * none of those is derived from `lastDefaults`. The write is skipped when
	 * the answer is unchanged, so a module answering the same rectangle every
	 * poll does not re-run the readers.
	 */
	$effect(() => {
		if (!defaultsFor) return;
		let next: Record<string, OverlayDefaultGeometry> | null = null;
		for (const spec of specs) {
			const offered = defaultsFor(spec, frame);
			if (!offered) continue;
			const held = lastDefaults[spec.id];
			if (
				held &&
				held.x === offered.x &&
				held.y === offered.y &&
				held.w === offered.w &&
				held.h === offered.h
			) {
				continue;
			}
			next ??= { ...lastDefaults };
			next[spec.id] = offered;
		}
		if (next) lastDefaults = next;
	});


	// ---- config mode -------------------------------------------------------

	let configMode = $state(false);
	const widgetActions = createWidgetActions(() => configMode);
	setContext(WIDGET_ACTIONS, widgetActions);

	/**
	 * Whether any widget in this session is being arranged from the SHIPPED
	 * number rather than from a placement it has been drawn at.
	 *
	 * Only true for a widget with no stored row AND no remembered
	 * game-anchored default, which is a first config session before the user
	 * has opened a temple. Saying so in the bar is the honest half of the
	 * fallback: the frame is a guess, and the guess moves the first time a
	 * board is read.
	 */
	const seededFromRegistry = $derived(
		configMode &&
			specs.some(
				(spec) => !stored[spec.id] && !lastDefaults[spec.id] && defaultsFor !== undefined
			)
	);



	/** The live CSS rectangles while config mode is on, by widget id. */
	let draft = $state<Record<string, WidgetRect>>({});
	/** Which widgets the user actually RESIZED in this config session. Only
	 *  these get a size persisted — see `sizeToPersist`. */
	let resizedThisSession = new Set<string>();
	/** What the Save/Cancel bar says when a save did not fully land. Null is
	 *  the ordinary state; anything else keeps config mode open. */
	let saveError = $state<OverlayNoticeProps | null>(null);
	/** The rendered container per widget, so entering config mode can seed a
	 *  content-sized widget's FRAME from what it actually measures. Its
	 *  POSITION never comes from here — see `seedRect`. */
	let nodes: Record<string, HTMLElement | undefined> = {};
	/** The cursor each widget's frame is advertising, by id. Kept as state and
	 *  written into the same `style` attribute Svelte owns: an imperative
	 *  `node.style.cursor` is erased the next time that attribute re-renders,
	 *  which for a widget is every drag frame. */
	let cursors = $state<Record<string, string>>({});

	// Re-entrancy guards. Every entry point here is an event or a pointer — two
	// `widget-config {on:true}` events, or a double-clicked Save, are ordinary,
	// and without these the second one reseeds the draft over a drag in progress
	// or runs the exit path twice.
	let entering = false;
	let exiting = false;
	let saving = $state(false);

	async function enterConfig(): Promise<void> {
		if (configMode || entering) return;
		entering = true;
		try {
			// The persisted map, freshly, before anything is seeded from it: the
			// window may have been created for this config session, in which case
			// the first `loadStored` is still in flight and `stored` is empty.
			// Seeding from an empty map would place every widget at its shipped
			// default and Save would then write that.
			await loadStored();
			const seeded: Record<string, WidgetRect> = {};
			for (const spec of specs) {
				const box = nodes[spec.id]?.getBoundingClientRect();
				const measured = box ? { x: box.left, y: box.top, w: box.width, h: box.height } : null;
				// Config mode always yields a spec (`unstoredDefaults`), so the
				// fallback to the registry's is never taken.
				const seed = seedRect(shipped(spec, true) ?? spec, stored[spec.id], measured, scaleFactor, host);
				// `null` means the stored rectangle cannot be converted because the
				// scale factor has not resolved. No draft entry, so no frame is drawn
				// for that widget — and Save refuses at scale 0 anyway, so there is
				// nothing to lose by leaving it out. Said out loud because a missing
				// frame in config mode otherwise reads as a broken widget.
				if (!seed) {
					log(`${spec.id} has no scale factor yet — leaving it out of this config session`);
					continue;
				}
				seeded[spec.id] = seed;
			}
			draft = seeded;
			resizedThisSession = new Set();
			cursors = {};
			saveError = null;
			configMode = true;
		} finally {
			entering = false;
		}
	}

	/** Ask Rust for a config-mode state and report which way it went. */
	async function setConfigMode(on: boolean): Promise<ConfigExitOutcome> {
		return await invoke('set_overlay_config_mode', { label: module, on }).then(
			() => ({ ok: true }) as ConfigExitOutcome,
			(error) => ({ ok: false, error }) as ConfigExitOutcome
		);
	}

	/**
	 * Leave config mode — but only once Rust says the window is out of it.
	 *
	 * The order is the point (POE-227). This used to clear `configMode` and the
	 * draft FIRST and then merely log a rejection, so a failed exit took the
	 * Save/Cancel bar off a window that was still interactive: a monitor-sized,
	 * invisible, always-on-top rectangle eating every click over the game with
	 * nothing on it to press. Now nothing local changes until the command
	 * resolves, and a refusal keeps the frames and names itself in the bar.
	 *
	 * A refusal ALSO re-asserts config mode, and that half is not belt-and-braces
	 * (see `widget-config-exit.ts`). Rust's exit path clears its registry flag
	 * even when the click-through re-arm failed — correct, or the mouse hook
	 * would skip this window forever and never repair it — which means the hook
	 * resumes repairing `WS_EX_TRANSPARENT` on the next mouse move. Without the
	 * re-assert the bar we just decided to keep would stop being clickable within
	 * one twitch of the cursor. `configExitDecision` words the bar from whether
	 * that landed: pressable again, or go back to Settings.
	 *
	 * `widget-config-end` is emitted on the Ok path only: it is what the layout
	 * restores the window and the module flag on, and what Settings clears
	 * `Configuring…` on. Emitting it after a refusal would end the session
	 * everywhere except on the window the user is still stuck inside. The
	 * layout's own deadline is what stops that stranding Settings forever.
	 */
	async function exitConfig(): Promise<void> {
		// Not in config mode is nothing to leave. Without this an `on: false`
		// aimed at a window that has already exited would invoke Rust again and
		// emit a second `widget-config-end`, and the layout's abandon path sends
		// exactly such a repeat on purpose (see `abandonWidgetConfig`) — a
		// stray one has to be free. It also matches `saveConfig`/`cancelConfig`,
		// which have always guarded on `configMode`.
		//
		// What this deliberately does NOT do is clear Rust's flag for a host that
		// never entered config mode locally (a missed event AND a failed catch-up
		// query). That window is interactive with no bar on it, and only the
		// layout can see it — which is why `abandonWidgetConfig` carries a direct
		// `set_overlay_config_mode(off)` belt rather than relying on this path.
		if (!configMode || exiting) return;
		exiting = true;
		try {
			const outcome = await setConfigMode(false);
			// Only after a refusal, and before the error is shown: the bar has to
			// be pressable by the time the user reads what it says.
			const reassert = outcome.ok ? null : await setConfigMode(true);
			const decision = configExitDecision(outcome, reassert);
			if (decision.keepConfigMode) {
				if (!outcome.ok) log(`could not return the window to click-through: ${outcome.error}`);
				if (reassert && !reassert.ok) {
					log(`could not re-assert config mode either — the bar may stop responding: ${reassert.error}`);
				}
				saveError = decision.error;
				return;
			}
			configMode = false;
			draft = {};
			resizedThisSession = new Set();
			saveError = null;
			try {
				await getCurrentWebviewWindow().emit('widget-config-end', { module });
			} catch (e) {
				log(`could not report the end of config mode: ${e}`);
			}
		} finally {
			exiting = false;
		}
	}

	async function saveConfig(): Promise<void> {
		if (!configMode || saving) return;
		if (scaleFactor === 0) {
			// Config mode STAYS OPEN. Every placement would be written at the
			// origin, so the save is refused — but leaving silently would look
			// exactly like a save that worked, and the frames the user arranged
			// would be gone with it. The scale factor usually resolves within a
			// frame or two, so Save is a retry.
			log('scale factor unresolved — refusing to save placements that would be wrong');
			saveError = {
				kind: 'error',
				header: 'Not saved',
				body: 'No window scale yet. Press Save again.'
			};
			return;
		}
		saving = true;
		const next: Record<string, WidgetGeometry> = { ...stored };
		const failed: string[] = [];
		try {
			for (const spec of specs) {
				const rect = draft[spec.id];
				if (!rect) continue;
				// A widget the user has never shown stays hidden: config mode places
				// it, the Show checkbox in Settings decides whether it is drawn.
				const visible = stored[spec.id]?.visible ?? true;
				const geometry = widgetGeometry(
					// Content sizing is the widget contract; a size is written only
					// when the user made one (`sizeToPersist`).
					sizeToPersist(spec, rect, resizedThisSession.has(spec.id), stored[spec.id]),
					scaleFactor,
					visible,
					// The host this placement was made against, so a later start on a
					// different monitor can rebase it instead of clamping it into a
					// corner (POE-239). The LIVE box, not the one the row was loaded
					// with: what is being saved is where the widget is now.
					host
				);
				try {
					await invoke('set_widget_geometry', { id: spec.id, geometry });
					// Only a write that actually landed joins the map. Committing
					// the whole draft and then reporting success is how a rejected
					// save reads as a saved one until the next restart.
					next[spec.id] = geometry;
				} catch (e) {
					failed.push(spec.label);
					log(`could not save the placement of ${spec.id}: ${e}`);
				}
			}
			stored = next;
		} finally {
			saving = false;
		}
		if (failed.length > 0) {
			// Config mode stays open with the draft intact: the frames are still
			// where the user put them, so Save is a retry rather than a redo.
			saveError = {
				kind: 'error',
				header: `Could not save ${failed.join(', ')}`,
				body: 'Placement unchanged. Press Save again.'
			};
			return;
		}
		await exitConfig();
	}

	async function cancelConfig(): Promise<void> {
		if (!configMode || saving) return;
		// Re-read rather than restore a snapshot taken on the way in: config mode
		// can begin before the first `get_widget_geometries` has answered, and a
		// snapshot of the empty map would have Cancel WIPE every placement the
		// user had. What is on disk is the only trustworthy "before".
		await loadStored();
		await exitConfig();
	}

	$effect(() => {
		let dropped = false;
		// Targeted at this window rather than broadcast, so a labelled `emit_to`
		// from Rust and a global `emit` from the app both arrive — a window-scoped
		// listener matches both, a bare `listen` matches only the second.
		const pending = getCurrentWebviewWindow().listen<{ module: string; on: boolean }>(
			'widget-config',
			(event) => {
				if (event.payload.module !== module) return;
				if (event.payload.on) void enterConfig();
				else void exitConfig();
			}
		);
		// The catch-up half of the ordering contract (`docs/OVERLAY-GUIDE.md`,
		// "Widget overlays"): Settings sets the flag in Rust BEFORE it emits, so a
		// window created for this very config session — and which therefore had no
		// listener when the event went out — still finds out.
		//
		// Chained onto the listener rather than run beside it: `listen` is itself
		// async, so a query that started first leaves a window in which the flag
		// reads false, the event fires, and nothing is registered to hear it. This
		// order can only duplicate, and `enterConfig` is idempotent.
		pending
			.then(() => {
				if (dropped) return;
				return invoke<boolean>('get_overlay_config_mode', { label: module });
			})
			.then((on) => {
				if (on && !dropped) return enterConfig();
			})
			.catch((e) => log(`could not read whether this window is in config mode: ${e}`));
		return () => {
			dropped = true;
			pending.then((unlisten) => unlisten()).catch((e) => log(`unlisten failed: ${e}`));
		};
	});

	// ---- dragging ----------------------------------------------------------

	interface Gesture {
		id: string;
		edge: ResizeEdge | null;
		startRect: WidgetRect;
		pointerX: number;
		pointerY: number;
	}
	let gesture: Gesture | null = null;

	function handlePointerDown(spec: WidgetSpec, event: PointerEvent): void {
		if (!configMode) return;
		const rect = draft[spec.id];
		if (!rect) return;
		event.preventDefault();
		gesture = {
			id: spec.id,
			edge: edgeFor(spec, rect, event.clientX - rect.x, event.clientY - rect.y),
			startRect: rect,
			pointerX: event.clientX,
			pointerY: event.clientY
		};
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
	}

	function handlePointerMove(spec: WidgetSpec, event: PointerEvent): void {
		if (!configMode) return;
		const rect = draft[spec.id];
		if (!rect) return;
		if (!gesture || gesture.id !== spec.id) {
			// Not dragging: the cursor advertises what a press would do. A widget
			// with no resize handles advertises `move` everywhere, including on
			// its border, because that is all a press there can do.
			const hovered = edgeFor(spec, rect, event.clientX - rect.x, event.clientY - rect.y);
			const cursor = hovered ? EDGE_CURSORS[hovered] : 'move';
			if (cursors[spec.id] !== cursor) cursors = { ...cursors, [spec.id]: cursor };
			return;
		}
		const dx = event.clientX - gesture.pointerX;
		const dy = event.clientY - gesture.pointerY;
		// A border press with no movement is not a resize, and counting it would
		// end this widget's content sizing for good.
		if (gestureResized(gesture.edge, dx, dy)) resizedThisSession.add(spec.id);
		draft = {
			...draft,
			[spec.id]: gesture.edge
				? resized(gesture.startRect, gesture.edge, dx, dy, host)
				: dragged(gesture.startRect, dx, dy, host)
		};
	}

	function handlePointerUp(event: PointerEvent): void {
		if (!gesture) return;
		gesture = null;
		const target = event.currentTarget as HTMLElement;
		if (target.hasPointerCapture(event.pointerId)) target.releasePointerCapture(event.pointerId);
	}

	// ---- clicks the mouse hook forwarded -----------------------------------

	$effect(() => {
		// Window-scoped, never a bare `listen`: Rust emits with `emit_to(label)`
		// and a bare listener registers for the `Any` target, which a labelled
		// emit does not match (guide, "Overlay types").
		const pending = getCurrentWebviewWindow().listen<{ label: string; x: number; y: number }>(
			'overlay-click',
			(event) => {
				const point = cssHotPoint(event.payload.x, event.payload.y, scaleFactor);
				if (!point) return;
				const el = document.elementFromPoint(point.x, point.y);
				if (!el) {
					log(`elementFromPoint found nothing at the forwarded click — DPI mismatch?`);
					return;
				}
				widgetActions.dispatch(el as HTMLElement);
			}
		);
		return () => {
			pending.then((unlisten) => unlisten()).catch((e) => log(`unlisten failed: ${e}`));
		};
	});

	// ---- placement ---------------------------------------------------------

	const placed = $derived(
		(storedLoaded ? specs : [])
			.map((spec) => {
				const rect = configMode ? draft[spec.id] : null;
				// In config mode the draft IS the rectangle, size included: the
				// frame the user is dragging has to be the box they see, not a
				// content measurement that changes under them.
				const unstored = rect ? null : shipped(spec);
				const placement: WidgetPlacement | null = rect
					? { x: rect.x, y: rect.y, width: rect.w, height: rect.h, maxWidth: null }
					: unstored
						? placementFor(unstored, stored[spec.id], scaleFactor, host)
						: null;
				return { spec, placement };
			})
			.filter((entry) => entry.placement !== null) as {
			spec: WidgetSpec;
			placement: WidgetPlacement;
		}[]
	);

	// ---- the config bar ----------------------------------------------------

	/**
	 * The bar's own box, in CSS px — BORDER-box, which is the unit the anchor
	 * clamps in: the bar carries a 1 px border, and `clientWidth` would report
	 * two pixels short of what has to fit inside the host.
	 *
	 * Zero until the first measurement lands. Seeding an estimate instead was
	 * worse in both directions — an estimate that is wrong by a hundred pixels
	 * places the bar and then visibly jumps it — so the bar is drawn
	 * `visibility: hidden` for the one frame that costs (see `barReady`). Hidden
	 * and not `display: none`, because a bar that is not laid out cannot be
	 * measured and the frame would never end.
	 */
	let barWidth = $state(0);
	let barHeight = $state(0);

	/** Whether the bar has measured itself. False for exactly one frame. */
	const barReady = $derived(barWidth > 0 && barHeight > 0);

	/**
	 * The rectangles the bar is placed against: the widgets being arranged, in
	 * the CSS pixels they are drawn at.
	 *
	 * Read off `placed` rather than off `draft` so a widget the draft carries but
	 * the host is NOT drawing — one whose stored rectangle could not be converted
	 * — is not part of the cluster the bar hides from.
	 */
	const configRects = $derived(
		configMode
			? placed.map((entry) => ({
					x: entry.placement.x,
					y: entry.placement.y,
					w: entry.placement.width ?? 0,
					h: entry.placement.height ?? 0
				}))
			: []
	);

	/** Where the bar goes — see `widget-config-bar.ts`. */
	const barAt = $derived(
		configBarAnchor(configRects, host, { width: barWidth, height: barHeight })
	);

	function boxStyle(placement: WidgetPlacement, cursor: string): string {
		const size = [
			placement.width === null ? '' : `width:${placement.width}px;`,
			placement.height === null ? '' : `height:${placement.height}px;`,
			// A ceiling, not a size: the widget still shrinks to its content, it
			// just stops growing at the width the registry ships. Without it a
			// content-sized widget inside a monitor-sized host is `max-content`,
			// and a one-line headline runs the width of the screen.
			placement.maxWidth === null ? '' : `max-width:${placement.maxWidth}px;`
		].join('');
		// The cursor rides the same attribute rather than being written onto the
		// node: Svelte owns this `style`, so an imperative write is erased on the
		// next drag frame.
		return `left:${placement.x}px;top:${placement.y}px;${size}--widget-cursor:${cursor};`;
	}
</script>

<div
	class="widget-host"
	class:config={configMode}
	use:useHotRects={{ module, scaleFactor }}
>
	{#each placed as entry (entry.spec.id)}
		<div
			class="widget"
			data-widget={entry.spec.id}
			class:config={configMode}
			style={boxStyle(entry.placement, cursors[entry.spec.id] ?? 'move')}
			bind:this={nodes[entry.spec.id]}
			role={configMode ? 'presentation' : undefined}
			onpointerdown={configMode ? (e) => handlePointerDown(entry.spec, e) : undefined}
			onpointermove={configMode ? (e) => handlePointerMove(entry.spec, e) : undefined}
			onpointerup={configMode ? handlePointerUp : undefined}
			onpointercancel={configMode ? handlePointerUp : undefined}
		>
			{@render content(entry.spec, configMode, entry.placement.height ?? undefined)}
			{#if configMode}
				<span class="widget-name">{entry.spec.label}</span>
			{/if}
		</div>
	{/each}

	<!-- The game-anchored widgets (POE-244). One layer the size of the window
	     per entry: the host has no placement to apply, so what it supplies is
	     the space to place inside and the frame to place with. Never in config
	     mode — there is nothing here to arrange. -->
	{#if anchored && !configMode}
		{#each anchoredSpecs as spec (spec.id)}
			<!-- The Show checkbox applies here too (POE-244 review). An anchored
			     widget has no persisted RECTANGLE, but `set_widget_geometry`
			     still writes a row for it when the checkbox is cleared, and
			     honouring only the placeable half made the callout the one
			     overlay surface with no way to switch it off. -->
			{#if stored[spec.id]?.visible !== false}
				<div class="anchored-layer" data-widget={spec.id}>{@render anchored(spec, frame)}</div>
			{/if}
		{/each}
	{/if}

	{#if configMode}
		<!-- Placed against the WIDGETS, not against the monitor (POE-245): the
		     host is a whole screen, and a bar pinned to its bottom edge is a
		     thousand pixels from the thing it acts on. `widget-config-bar.ts`
		     owns the arithmetic; the size is measured back out of the DOM
		     because the copy in it is variable-length — a failed save names
		     itself here. -->
		<div
			class="config-bar"
			style="left:{barAt.x}px;top:{barAt.y}px;{barReady ? '' : 'visibility:hidden;'}"
			bind:offsetWidth={barWidth}
			bind:offsetHeight={barHeight}
		>
			<div class="config-copy">
				<span class="config-title">Arrange widgets</span>
				<!-- The bar is the ONLY report a failed save gets: an overlay window
				     has no devtools and no status line, and a Save that silently
				     dropped a widget reads as one the user never moved. -->
				<div class="config-hint" class:failed={saveError !== null}>
					{#if saveError}
						<OverlayNotice {...saveError} />
					{:else if seededFromRegistry}
						Drag a panel to move it · drag its edges to resize — one of these is at its
						shipped default and the game will place it once a board is read
					{:else}
						Drag a panel to move it · drag its edges to resize
					{/if}
				</div>
			</div>
			<button class="config-btn save" disabled={saving} onpointerup={saveConfig}>
				{saving ? 'Saving…' : 'Save'}
			</button>
			<button class="config-btn cancel" disabled={saving} onpointerup={cancelConfig}>Cancel</button>
		</div>
	{/if}
</div>

<style>
	/* The window is the whole game monitor (POE-237). Outside config mode nothing here
	   takes the mouse: OS-level click-through is `WS_EX_TRANSPARENT`, and this
	   is the webview half of the same promise. The exception is `[data-hot]`
	   below — those must be hit-testable so `elementFromPoint` can resolve a
	   click the mouse hook forwarded. */
	.widget-host {
		position: fixed;
		inset: 0;
		width: 100vw;
		height: 100vh;
		pointer-events: none;
		background: transparent;
	}

	/* `border-box` stops at this host, and lives here rather than in the shared
	   overlay layout's reset (`routes/overlay/+layout.svelte`).

	   The host needs it: a widget's box is sized in the SAME pixels its
	   placement is persisted in, so a `.panel` given the registry's 200 px under
	   the default `content-box` renders 220 wide once its padding is added and
	   the widget is not the size the user placed. Nothing else in an overlay
	   window needs it, and the five windows that predate the widget engine were
	   laid out under `content-box` — a global reset silently narrowed the
	   comparator's table from 582 px to 560. */
	.widget-host,
	.widget-host :global(*) {
		box-sizing: border-box;
	}

	/* Config mode takes the whole window, which is what `set_overlay_config_mode`
	   already did on the Rust side — the webview receives those clicks natively
	   and the mouse hook skips this window entirely. The TINT is the affordance
	   (POE-245): the previous session was announced only by a 3 px frame around
	   each widget and an 11 px strip at the bottom of the monitor, so a user who
	   pressed Configure and looked at the game could not tell whether anything
	   had happened. Dimming the whole screen is unmistakable, and it exists only
	   while config mode is on, so nothing the player sees while playing changes. */
	.widget-host.config {
		pointer-events: auto;
		background: rgb(6 8 12 / 32%);
	}

	.widget {
		position: absolute;
		pointer-events: none;
	}

	/* A game-anchored widget's canvas: the whole window, so the module can put
	   its content at a coordinate it computed from the game's geometry, and an
	   arrow can run from one of those coordinates to another. Click-through like
	   everything else here; a `[data-hot]` element inside it is claimed by the
	   host's own `useHotRects`, which queries the whole subtree. */
	.anchored-layer {
		position: absolute;
		inset: 0;
		pointer-events: none;
	}

	/* A button a widget declares. `pointer-events: auto` is not what lets the
	   player click it — the window is click-through at the OS level — it is what
	   lets `document.elementFromPoint` find it when the hook forwards the click. */
	.widget :global([data-hot]),
	.anchored-layer :global([data-hot]) {
		pointer-events: auto;
	}

	.widget.config {
		pointer-events: auto;
		border: 3px solid var(--color-lab-red);
		border-radius: 4px;
		/* The frame is drawn OUTSIDE the widget's own box, so turning config mode
		   on does not move the content the user is placing. */
		box-sizing: content-box;
		margin: -3px;
		/* A widget whose module is currently drawing nothing still has to be
		   grabbable — the placeholder inside it is a line of text, and a frame
		   that collapsed to it would be smaller than its own grab zone. */
		min-width: 96px;
		min-height: 28px;
		/* Set per widget in `boxStyle`, because Svelte owns this attribute. */
		cursor: var(--widget-cursor, move);
	}

	.widget-name {
		position: absolute;
		top: -3px;
		left: -3px;
		padding: 2px 7px;
		font-size: 12px;
		font-weight: 700;
		color: var(--color-lab-bg);
		background: var(--color-lab-red);
		border-radius: 3px 0 3px 0;
		white-space: nowrap;
	}

	/* `left`/`top` come from `configBarAnchor` in the markup — the bar follows the
	   widgets, so there is no `transform` to unwind and the helper's numbers are
	   the whole answer. `max-width` is what keeps a long save error from growing
	   the bar past the monitor; the copy column wraps inside it. */
	.config-bar {
		position: absolute;
		display: flex;
		gap: 12px;
		align-items: center;
		max-width: calc(100vw - 32px);
		padding: 10px 14px;
		background: rgb(15 17 23 / 96%);
		border: 1px solid var(--color-lab-red);
		border-radius: 8px;
		box-shadow: 0 6px 24px rgb(0 0 0 / 55%);
		pointer-events: auto;
	}

	.config-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.config-title {
		font-size: 15px;
		font-weight: 700;
		color: var(--color-lab-red);
		white-space: nowrap;
	}

	/* 14 px, not the 11 px this shipped at: the bar is read at arm's length over
	   a game, and the hint is also where a refused save names itself. */
	.config-hint {
		max-width: 46ch;
		font-size: 14px;
		color: var(--color-lab-text-secondary);
	}

	.config-hint.failed {
		max-width: none;
	}

	.config-hint.failed :global(.notice) {
		max-width: 46ch;
		min-height: 0;
		padding: 0;
		border: 0;
		background: transparent;
		font-size: 14px;
	}

	/* 32 px tall and 14 px of type. The pointer is mid-drag when the user reaches
	   for these, so they have to be a target rather than a strip. */
	.config-btn {
		min-height: 32px;
		padding: 6px 18px;
		font-size: 14px;
		font-weight: 600;
		color: var(--color-lab-text);
		background: var(--color-lab-surface);
		border: 1px solid var(--color-lab-border);
		border-radius: 4px;
		cursor: pointer;
	}

	.config-btn.save {
		color: var(--color-lab-bg);
		background: var(--color-lab-green);
		border-color: var(--color-lab-green);
	}

	.config-btn:disabled {
		cursor: default;
		opacity: 0.6;
	}
</style>
