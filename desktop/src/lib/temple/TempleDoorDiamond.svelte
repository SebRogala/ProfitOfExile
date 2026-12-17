<script lang="ts">
	/**
	 * The current room's own shape, drawn over the game (POE-244, reworked in
	 * POE-248).
	 *
	 * The problem it exists for: the door is opened INSIDE the room, during the
	 * timed incursion, and by then the layout panel and the diamond the game
	 * draws next to the room name are both gone. Every surface keyed on the
	 * panel being on screen disappears at exactly the moment the player has to
	 * act on it, and a direction-only arrow was considered and rejected — a
	 * four-to-six-door room has nothing to orient an arrow by.
	 *
	 * So the widget carries the room geometry itself: the SAME isometric
	 * rectangle the panel draws, at the same rotation, and on it only what the
	 * player acts on.
	 *
	 * # What it draws, and what it deliberately does not
	 *
	 * - the OUTLINE, always;
	 * - every corridor the read SETTLED, in the game's own colours: green for a
	 *   passage, red for a wall;
	 * - the advisor's door, purple and bigger, carrying the NAME of the room it
	 *   opens into (POE-261) — that one exit and no other;
	 * - the door a SECOND Stone of Passage would buy — or, when the move opens
	 *   nothing, the convenience door that shortens the walk — in the same
	 *   purple at half opacity and a radius between the two;
	 * - BOTH kills, as cyan glyphs on the two architect icon spots inside the
	 *   room — an up-arrow for an `upgrade`, a two-way arrow for a `change` —
	 *   with the block the advisor did NOT choose at a quarter opacity. Which
	 *   HALF each sits in is keyed on the blocks' OCR rects, not on their kinds;
	 *   see `killGlyphs`.
	 *
	 * **Faint is the alternative.** One rule, two marks: the conditional door
	 * and the kill nobody chose are both drawn, both dimmed, and neither is an
	 * instruction. Everything at full strength is a thing to do now.
	 *
	 * Gone with POE-248: the grey seals for a corridor the read could not settle
	 * (`doorWarning` says that in words instead), the `KILL <architect> → <room>`
	 * line and the `open <edge>` line. The kill is a MARK now, not a sentence:
	 * the game's own panel puts one architect icon in each half of the room
	 * diamond, so marking the right half says which block to click and the
	 * glyph's shape says which kind of kill it is, without anything to read. The
	 * callout still spells it out in words while the panel is up.
	 *
	 * The RED seals came back the same day they went (owner, in game): hiding
	 * the closed corridors was the wrong half of *"the seals add chaos"* — the
	 * grey was the chaos, and a room drawn with only its open walls is not the
	 * room the player is standing in.
	 *
	 * The one line that stayed is `warning` — see its prop.
	 *
	 * # The `reading…` line (POE-276)
	 *
	 * While a read is in progress the widget says so, in the merc strip's
	 * status-line language: muted 11 px text and a beating dot, at the FOOT.
	 * On the first read of an incursion there is no room yet, so the frame
	 * carries the line alone (`diamond` null); on a re-read the previous room
	 * stays drawn and the line sits under it until the new result replaces
	 * both. POE-244 retired the reader's status lines from this overlay; this
	 * one is the owner's later ask and is the door widget's only — see
	 * `doorWidget()` in `view.ts`, which decides both halves.
	 *
	 * # Every coordinate here is Rust's
	 *
	 * `overlay-geometry.ts`'s `diamondGeometry` maps `layout.diamond` — the
	 * outline from `markers::diamond_corners()`, the seal positions from
	 * `markers::seal_position()` and the icon spots from
	 * `markers::architect_icons()` — into a `viewBox` and a set of points. This
	 * file multiplies nothing, the same discipline `TempleLattice.svelte`
	 * follows with the board: the shape is a FIT against measured boards, and a
	 * second copy of it here would be a second answer that a re-fit leaves
	 * behind.
	 */
	import {
		diamondGeometry,
		killGlyphs,
		sealVisible,
		type ArchitectKind
	} from './overlay-geometry';
	import { EDGE_STATE_LABEL } from './view';
	import type { DiamondView, EdgeId, ExitLabelView, LayoutView, OfferView } from './slice';

	let {
		diamond,
		reading,
		layout,
		suggested,
		secondary,
		room,
		exit,
		offer,
		offers,
		warning,
		doorReason = null,
		settledHeight
	}: {
		/** The room's shape, its seals and the two icon spots, as Rust
		 *  published them — or null when there is no room to draw yet (the
		 *  first read of an incursion), and the frame then carries `reading`
		 *  alone. With both null the widget draws nothing. */
		diamond: DiamondView | null;
		/** The in-progress line, or null — `doorWidget()`'s `reading`. */
		reading: string | null;
		/** The board the seal states are read off — `edgeState`'s input. */
		layout: LayoutView | null;
		/** The corridors the top recommendation wants opened. */
		suggested: readonly EdgeId[];
		/** The corridor drawn FAINT, or null — `faintDoor()` over the advice:
		 *  the door a SECOND Stone of Passage would buy, or the convenience door
		 *  when the move opens nothing. Rust's answer either way; never merged
		 *  into `suggested`, which is what to open NOW. */
		secondary: EdgeId | null;
		/** The room's name, or null when neither source named it. */
		room: string | null;
		/** The room the SOLID PURPLE exit opens into, or null (POE-261) —
		 *  `recommendedExit()` over the advice. Rust named it, off the far
		 *  plate's own read tier; this file draws the string and looks nothing
		 *  up. Null when the move opens no door or the plate behind it did not
		 *  resolve, and the seal is then drawn unlabelled: an unread room named
		 *  by guess is worse than an unnamed one. */
		exit: ExitLabelView | null;
		/** The architect block the advisor chose, or null when the ranking named
		 *  none. Its `rect` is what places the glyph — the half of the room the
		 *  game drew this block's icon in — and its `kind` is what shapes it. */
		offer: OfferView | null;
		/** Every block this read parsed, so the chosen one's rect has siblings
		 *  to be above or below. One block alone orders nothing. */
		offers: readonly OfferView[];
		/** The one line that says not to act on these doors, or null. See
		 *  `view.ts`'s `doorWarning`. Now that an unsettled corridor is drawn
		 *  NOWHERE, this is the only thing left saying the shape may be wrong,
		 *  which is why it is still here. */
		warning: string | null;
		doorReason?: string | null;
		settledHeight?: number;
	} = $props();

	const geometry = $derived(
		diamond ? diamondGeometry(diamond, layout, suggested, secondary, exit) : null
	);
	const drawn = $derived(geometry ? geometry.seals.filter(sealVisible) : []);
	const glyphs = $derived(diamond ? killGlyphs(diamond, offer, offers) : []);
	const showReason = $derived(doorReason !== null && suggested.length === 0);
	let settledWidth = $state(0);

	/**
	 * The two kill marks, in the room's own units, centred on the origin.
	 *
	 * Inline paths and not an image: an overlay window loads no assets, and the
	 * game's own icon art would have to be cropped out of the capture to be
	 * used — worth doing as polish, not now.
	 *
	 * `GLYPH_HALF` is the extent either side of the spot: about a fifth of the
	 * room's short wall, which is the size the panel draws its own icons at.
	 */
	const GLYPH_HALF = 0.18;
	/**
	 * How far above and below the centre the change glyph's two shafts sit.
	 *
	 * MEASURED against the shipped widget: at 190 px the viewBox is ~3.72 units
	 * wide, i.e. ~51 px per unit. The first draft put the shafts at ±0.072 —
	 * 7.4 px apart, against 6 px of dark halo — which left about a pixel of
	 * daylight and read as one bar. ±0.12 is 12.3 px apart against a 4 px halo,
	 * so 8 px of gap survives, and the two arrows stay two arrows.
	 */
	const SHAFT = 0.12;
	const GLYPH: Record<ArchitectKind, string> = {
		// An up-arrow: the kill lifts this room a tier.
		upgrade: `M 0 ${GLYPH_HALF} L 0 ${-GLYPH_HALF} M ${-GLYPH_HALF * 0.62} ${-GLYPH_HALF * 0.3} L 0 ${-GLYPH_HALF} L ${GLYPH_HALF * 0.62} ${-GLYPH_HALF * 0.3}`,
		// Two opposed arrows: the kill swaps this room for another line. The
		// upper one points right, the lower one left.
		change: `M ${-GLYPH_HALF * 0.9} ${-SHAFT} L ${GLYPH_HALF * 0.9} ${-SHAFT} M ${GLYPH_HALF * 0.4} ${-SHAFT - GLYPH_HALF * 0.45} L ${GLYPH_HALF * 0.9} ${-SHAFT} L ${GLYPH_HALF * 0.4} ${-SHAFT + GLYPH_HALF * 0.45} M ${GLYPH_HALF * 0.9} ${SHAFT} L ${-GLYPH_HALF * 0.9} ${SHAFT} M ${-GLYPH_HALF * 0.4} ${SHAFT - GLYPH_HALF * 0.45} L ${-GLYPH_HALF * 0.9} ${SHAFT} L ${-GLYPH_HALF * 0.4} ${SHAFT + GLYPH_HALF * 0.45}`
	};
</script>

{#if geometry || reading}
	<div class="door panel">
		{#if geometry}
			<div
				class="settled"
				class:fit={showReason}
				style:height={showReason && settledHeight !== undefined
					? `calc(${settledHeight}px - 2 * (var(--frame-padding-y) + var(--frame-border)))`
					: undefined}
				bind:clientWidth={settledWidth}
			>
				{#if room}
					<p class="room">{room}</p>
				{/if}
				<!-- The positioning context for the exit label, and nothing else. The label
				     is pinned INSIDE the shape's own box so it moves with the seal at any
				     widget size and costs the widget no height — see `ExitLabelPlacement`,
				     which is the whole of why it cannot leave the footprint. -->
				<div
					class="stage"
					style:aspect-ratio={showReason ? geometry.aspectRatio : undefined}
					style:max-height={showReason && settledWidth > 0
						? `${settledWidth / geometry.aspectRatio}px`
						: undefined}
				>
					{#if exit && geometry.exitLabel}
						{@const at = geometry.exitLabel}
						<!-- ONE label, and only ever on the solid purple seal: `exitLabel` is
						     null unless the door Rust named is a seal this shape classified
						     `suggested`. -->
						<p
							class="exit"
							class:from-right={at.side === 'right'}
							style="{at.side}:{at.inset}%;top:{at.top}%;max-width:{at.width}%"
						>
							{exit.name}
						</p>
					{/if}
					<svg
						class="shape"
						viewBox={geometry.viewBox}
						style="aspect-ratio:{geometry.aspectRatio}"
						role="img"
						aria-label="the room's doors"
					>
						<polygon
							class="outline"
							points={geometry.outline}
							vector-effect="non-scaling-stroke"
						/>
						{#each drawn as seal (seal.edge)}
							<circle
								class="seal {seal.state} {seal.kind}"
								cx={seal.x}
								cy={seal.y}
								r={seal.radius}
								vector-effect="non-scaling-stroke"
							>
								<title>{seal.edge} — {EDGE_STATE_LABEL[seal.state]}</title>
							</circle>
						{/each}
						{#each glyphs as mark, i (i)}
							<!-- Drawn twice: a dark stroke underneath so the cyan reads over the
							     game's own gold and dark-red panel art, then the glyph itself.
							     Both are non-scaling, so the widget can be dragged to any size
							     and the mark keeps the weight it was designed at. The whole
							     group fades for the block nobody chose, so the halo fades with
							     it and the faint mark keeps its own separation from the art. -->
							<g
								class="glyph"
								class:faint={!mark.chosen}
								transform="translate({mark.position.x} {mark.position.y})"
							>
								<path class="kill-shadow" d={GLYPH[mark.kind]} vector-effect="non-scaling-stroke" />
								<path class="kill" d={GLYPH[mark.kind]} vector-effect="non-scaling-stroke">
									<title
										>{mark.chosen
											? `kill the ${mark.kind} architect`
											: `the ${mark.kind} block, not chosen`}</title
									>
								</path>
							</g>
						{/each}
					</svg>
				</div>
				{#if showReason}
					<p class="reason">{doorReason}</p>
				{/if}
				{#if warning}
					<!-- Never dropped to make the widget smaller: it is the one line that
					     says the shape above it may be wrong, and it is on the only surface
					     still up once the player is inside the room. -->
					<p class="warn">{warning}</p>
				{/if}
			</div>
		{/if}
		{#if reading}
			<!-- The merc strip's pulse line, and LAST in the column on purpose:
			     everything above it is laid out before it, so the room name, the
			     shape and the warning keep their place and size whether it is here
			     or not. -->
			<p class="status">
				<span class="dot"></span>
				<span>{reading}</span>
			</p>
		{/if}
	</div>
{/if}

<style>
	.panel {
		--frame-padding-y: 6px;
		--frame-border: 1px;
		padding: var(--frame-padding-y) 8px;
		background: rgb(15 17 23 / 82%);
		border: var(--frame-border) solid var(--color-lab-border);
		border-radius: 6px;
		color: var(--color-lab-text);
	}

	.door {
		display: flex;
		flex-direction: column;
		gap: 2px;
		align-items: center;
		/* The widget box decides the width — the host applies the registry's
		   shipped width as a max-width until the user resizes it, and a fixed
		   number here would ignore that resize. */
		width: 100%;
	}

	.settled {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 2px;
		width: 100%;
	}

	.fit {
		min-height: min-content;
	}

	.fit .stage {
		display: flex;
		align-items: center;
		flex: 1 1 0;
		min-height: 0;
		margin-block: auto;
		width: auto;
		max-width: 100%;
	}

	.fit > p {
		flex-shrink: 0;
	}

	.room {
		font-size: 11px;
		color: var(--color-lab-text-secondary);
		text-align: center;
	}

	/* Full width, and the viewBox does all the scaling. The `aspect-ratio` is
	   set from `diamondGeometry` in the markup, not written here: it depends on
	   the fitted outline AND on the largest seal's margin, so a number in this
	   stylesheet would letterbox the shape the first time either moved. */
	.shape {
		width: 100%;
		height: auto;
	}

	/* The shape's own box, and the exit label's positioning context. It has no
	   size of its own: the `<svg>` inside it is `width: 100%` with an
	   `aspect-ratio`, so the stage is exactly the shape, which is the box
	   `ExitLabelPlacement`'s percentages are stated in. */
	.stage {
		position: relative;
		width: 100%;
	}

	/* The name of the room the solid purple exit opens into (POE-261).
	   OUT OF FLOW, and that is the load-bearing part: the door widget's shipped
	   190x215 rectangle is what `doorDefaultPlacement` clears the module's own
	   read regions with, so a label that added a line under the shape would
	   grow the drawn box past the rectangle that clearance was computed for
	   (ADR-019; the one line that does, `.status` below, is allowed by its
	   2026-09-11 amendment). Pinned instead, at the seal's own height and running INWARD
	   across the room — `inset` + `max-width` is the whole stage, so the text
	   wraps rather than ever leaving the widget.

	   11px and `--color-lab-text`: the widget's own text size, at full strength
	   because this is a thing to do now, the same rule that keeps the
	   alternatives faint. The dark halo does the job `.kill-shadow` does for
	   the glyphs — it has the room's fill and the game behind it. */
	.exit {
		position: absolute;
		transform: translateY(-50%);
		font-size: 11px;
		line-height: 1.3;
		color: var(--color-lab-text);
		text-align: left;
		text-shadow:
			0 0 3px rgb(4 6 10 / 90%),
			0 0 3px rgb(4 6 10 / 90%);
		/* It lies OVER the shape, unlike the flow lines, so a drag started
		   on the name still has to reach the widget frame. */
		pointer-events: none;
	}

	.exit.from-right {
		text-align: right;
	}

	.outline {
		fill: rgb(40 34 22 / 55%);
		stroke: var(--color-lab-yellow);
		stroke-width: 2;
	}

	.seal {
		stroke: var(--color-lab-bg);
		stroke-width: 1;
	}

	/* The game's own two colours, and they are the whole point of drawing the
	   closed ones: the widget replaces the panel's diamond during the incursion,
	   and a room with only its open walls marked is not this room. `sealVisible`
	   withholds one corridor and one only — the kind the read could not settle,
	   which `doorWarning` says in words. */
	.seal.open {
		fill: var(--color-lab-green);
	}

	.seal.closed {
		fill: var(--color-lab-red);
	}

	/* The door a SECOND stone would buy, or the convenience door when the move
	   opens nothing. The same purple as the suggestion, at half strength and
	   (in the geometry) between the two radii — faint is the
	   alternative, the same rule `.glyph.faint` follows. After the state rules
	   above on purpose: both are one class deep, so source order is what makes
	   the advice win over the corridor's own colour. */
	.seal.secondary {
		fill: var(--color-lab-purple);
		fill-opacity: 50%;
		stroke: var(--color-lab-text);
		stroke-opacity: 50%;
	}

	/* The advisor's door. Bigger is `SEAL_RADIUS_SUGGESTED` in the geometry —
	   here it is only the colour and the ring, so the size claim lives in one
	   place and is testable. */
	.seal.suggested {
		fill: var(--color-lab-purple);
		stroke: var(--color-lab-text);
		stroke-width: 2;
	}

	/* Cyan, and deliberately not red: red is the colour the GAME uses for a
	   closed seal, and a mark that borrows it would read as one more door. */
	.kill {
		fill: none;
		stroke: var(--color-lab-cyan);
		stroke-width: 3;
		stroke-linecap: round;
		stroke-linejoin: round;
	}

	/* The block the advisor did NOT choose. 0.25 and not 0.1: over the dark room
	   fill a tenth is not there at all, and the mark exists to be seen as the
	   other option rather than guessed at. Same size and same cyan — only the
	   strength says which is which, which is the rule the secondary seal shares. */
	.glyph.faint {
		opacity: 0.25;
	}

	.kill-shadow {
		fill: none;
		stroke: rgb(4 6 10 / 90%);
		/* One pixel of dark either side of the 3 px glyph — enough to separate
		   the cyan from the game's gold and dark-red panel art, and thin enough
		   that the change glyph's two shafts keep visible daylight between them
		   at the shipped widget width. 6 px closed that gap. */
		stroke-width: 4;
		stroke-linecap: round;
		stroke-linejoin: round;
	}

	.warn,
	.reason {
		font-size: 11px;
		line-height: 1.3;
		text-align: center;
	}

	/* The same yellow the unread plate uses — one colour for "this is not
	   settled" across every temple surface. */
	.warn {
		color: var(--color-lab-yellow);
	}

	.reason {
		width: 100%;
		color: var(--color-lab-text-secondary);
	}

	/* The `reading…` line (POE-276) — the merc strip's `.status` / `.dot`,
	   restated: 11px in the secondary text colour, a 6 px green dot that beats
	   while something is looking. Muted, because it is a pulse and not an
	   instruction; the dot is what says "alive".

	   In flow at the foot of the column, so it cannot move or resize the shape
	   above it: it sits outside the settled column. What it does add is one line
	   to the bottom of the box. That is only while the status is `reading`, and
	   `run::full_read` publishes `reading` after the grab its read works from and
	   replaces it with the result before the loop sleeps for the next grab — so
	   the longer box is not in a frame the module reads (ADR-019), given the
	   result reaches this window within the 650 ms sleep. */
	.status {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 11px;
		color: var(--color-lab-text-secondary);
	}

	.dot {
		width: 6px;
		height: 6px;
		flex: 0 0 auto;
		border-radius: 50%;
		background: var(--color-lab-green);
		animation: beat 1.6s ease-in-out infinite;
	}

	@keyframes beat {
		0%,
		100% {
			opacity: 1;
		}
		50% {
			opacity: 0.35;
		}
	}
</style>
