/**
 * Lab Compass navigation engine.
 *
 * Tracks player position in the labyrinth using daily layout data and
 * lab-nav events from Rust. Computes optimal routes based on strategy.
 *
 * Pure functions — no side effects, no Svelte reactivity. The overlay
 * page calls these and stores the result in $state.
 */

import { normalizeDirections, resolvePreset, type RoomConnection, type RoomPreset } from './room-presets';

// --- Types ---

export interface LabLayoutRoom {
	name: string;
	areacode: string;
	id: string;
	x: string;
	y: string;
	contents: string[];
	exits: Record<string, string>;
	dangerous?: string;
	secret_passage?: string;
	content_directions?: string[];
}

export interface LabLayout {
	difficulty: string;
	date: string;
	weapon: string;
	phase1: string;
	phase2: string;
	trap1: string;
	trap2: string;
	rooms: LabLayoutRoom[];
}

export interface LabSection {
	roomIds: string[];
	startRoom: string;
	endRoom: string; // Aspirant's Trial that ends this section
}

export type RouteStrategy =
	| 'shortest'
	| 'darkshrines-on-route'
	| 'darkshrines'
	| 'darkshrines-argus'
	| 'everything';

/**
 * Whether a strategy may let a darkshrine decide between two EQUAL-cost routes.
 *
 * 'shortest' means shortest, full stop — no content steers it, not even for
 * free. 'darkshrines-on-route' is the same search with the tiebreak switched
 * on: it never lengthens a route, it only picks the shrine-richer of two routes
 * that cost the same. The strategies that make shrines mandatory targets keep
 * the tiebreak too, for shrines that are not themselves targets.
 */
function prefersDarkshrines(strategy: RouteStrategy): boolean {
	return strategy !== 'shortest';
}

export interface NavState {
	layout: LabLayout | null;
	inLab: boolean;
	finished: boolean;
	currentRoom: string | null;
	possibleRooms: Set<string>;
	previousRoom: string | null;
	plannedRoute: string[];
	targetRooms: string[];
	strategy: RouteStrategy;
	goldenKeys: number;
	lockedDoors: [string, string][];
	portalRooms: Set<string>;
	sections: LabSection[];
	adjacency: Map<string, string[]>;
	roomById: Map<string, LabLayoutRoom>;
	/** Each room's connections with directions normalized onto its preset's doors. */
	exitDirections: Map<string, RoomConnection[]>;
}

export type NavEvent =
	| { type: 'PlazaEntered' }
	| { type: 'RoomChanged'; name: string }
	| { type: 'LabStarted' }
	| { type: 'SectionFinished' }
	| { type: 'LabFinished' }
	| { type: 'IzaroBattleStarted' }
	| { type: 'PortalSpawned' }
	| { type: 'LabExited' };

// --- Factory ---

export function createNavState(): NavState {
	return {
		layout: null,
		inLab: false,
		finished: false,
		currentRoom: null,
		possibleRooms: new Set(),
		previousRoom: null,
		plannedRoute: [],
		targetRooms: [],
		strategy: 'darkshrines-on-route',
		goldenKeys: 0,
		lockedDoors: [],
		portalRooms: new Set(),
		sections: [],
		adjacency: new Map(),
		roomById: new Map(),
		exitDirections: new Map(),
	};
}

// --- Layout loading ---

export function loadLayout(state: NavState, layout: LabLayout): NavState {
	const roomById = new Map<string, LabLayoutRoom>();
	const adjacency = new Map<string, string[]>();

	for (const room of layout.rooms) {
		roomById.set(room.id, room);
		if (!adjacency.has(room.id)) adjacency.set(room.id, []);
	}

	// Rooms opening a new section. Needed before the adjacency build, to keep the
	// trial gate one-way (below).
	const sectionFirstRooms = computeSectionFirstRooms(layout.rooms);

	// Build adjacency from exits. Normal exits are bidirectional, with two
	// one-way exceptions — both of them doors the game only opens from one side.
	//
	// SECRET PASSAGES ('C'): a hidden door openable from one side. Walking into
	// the destination room does not let you walk back out through it, so adding
	// the reverse edge invents a traversal the game does not allow — the router
	// would then hand the player a route that dead-ends.
	//
	// TRIAL GATES: once Izaro is beaten and the player steps into the next
	// section, they cannot walk back into the trial room. Without this, the
	// already-beaten trial behind the player counts as adjacent to the room they
	// are standing in — and since all three Izaro rooms share the name
	// "Aspirant's Trial", the RoomChanged handler resolves that name by
	// adjacency. On a zig-zag layout (where the x-coordinate fallback cannot
	// break the tie either) it goes ambiguous and drops the tracked position.
	//
	// LabCompass gates its reverse-edge pass on both conditions in one
	// expression (labyrinthdata.cpp:271).
	for (const room of layout.rooms) {
		for (const [direction, targetId] of Object.entries(room.exits)) {
			const neighbors = adjacency.get(room.id)!;
			if (!neighbors.includes(targetId)) neighbors.push(targetId);

			if (direction === 'C') continue;
			const isTrialGate =
				room.name.toLowerCase() === "aspirant's trial" && sectionFirstRooms.has(targetId);
			if (isTrialGate) continue;

			const reverseNeighbors = adjacency.get(targetId);
			if (reverseNeighbors && !reverseNeighbors.includes(room.id)) {
				reverseNeighbors.push(room.id);
			}
		}
	}

	// Detect sections: split at Aspirant's Trial rooms
	const sections = detectSections(layout.rooms, sectionFirstRooms);

	// --- Golden door / golden key locking ---
	//
	// CORE RULE:
	//   When a section contains a golden door, the golden-key room MUST be part
	//   of the planned route — the key is needed to cross the door and reach
	//   the trial / treasure.
	//
	// EXCEPTION:
	//   When a secret passage (or any alternate adjacency) lets the player
	//   reach the section end without crossing the golden door at all, the
	//   key room is skipped and the bypass route is used instead.
	//
	// The mechanism below encodes this by marking the door room's FORWARD
	// edges (toward the trial) as "locked" until the key is collected.
	// `routeWithGoldenDoor` then:
	//   - builds an unlocked adjacency (door forward-edges removed),
	//   - tries to find a bypass (the exception); if one exists, uses it,
	//   - otherwise requires the key room as a mandatory waypoint.
	//
	// FORWARD DETECTION:
	//   A door neighbor is "forward" (past the door) iff its shortest path
	//   from the lab start is LONGER through the door than around it — i.e.
	//   it's topologically deeper in the lab than the door itself. We use
	//   BFS distance from the start room for this, NOT raw x-coordinate.
	//
	//   (Zig-zag layouts — like uber-2026-04-17 "mansion halls" — can place
	//   the entry room at a higher x than the door room. A pure x-coordinate
	//   heuristic mis-locks the entry edge, strands the key room behind the
	//   "locked" entry, and the router silently falls back to a plain cheapest
	//   path that waltzes through the door without picking up the key. The test
	//   `should route through key room on zig-zag layouts ...` guards this.)
	const lockedDoors = deriveLockedDoors(layout.rooms, adjacency, roomById);
	const oldLayout = state.layout;
	const sameLayout =
		oldLayout !== null && oldLayout.date === layout.date && oldLayout.difficulty === layout.difficulty;
	const anchor =
		sameLayout && (state.currentRoom !== null || state.inLab) ? getReplanAnchor(state) : undefined;
	const keepProgress = anchor !== undefined && roomById.has(anchor);

	const newState: NavState = {
		...state,
		layout,
		currentRoom: keepProgress ? state.currentRoom : null,
		previousRoom: keepProgress ? state.previousRoom : null,
		possibleRooms: keepProgress ? state.possibleRooms : new Set(),
		roomById,
		adjacency,
		sections,
		lockedDoors,
		goldenKeys: keepProgress ? state.goldenKeys : 0,
		portalRooms: new Set(),
		exitDirections: deriveExitDirections(layout.rooms, sectionFirstRooms),
	};

	// Targets FIRST: computeRoute reads newState.targetRooms, so computing the
	// route before them routes against the previous layout's targets. Callers
	// that call setStrategy right afterwards mask it; importing a poelab file
	// (PlannerPage.svelte) does not, and renders a wrong route until the
	// strategy dropdown is touched.
	newState.targetRooms = getTargetRooms(newState, state.strategy);
	if (keepProgress && oldLayout) {
		const spentLocks = deriveLockedDoors(oldLayout.rooms, state.adjacency, state.roomById)
			.filter(([a, b]) => !state.lockedDoors.some(([x, y]) => a === x && b === y));
		newState.lockedDoors = lockedDoors.filter(
			([a, b]) => !spentLocks.some(([x, y]) => a === x && b === y),
		);
		const oldTargets = getTargetRooms(state, state.strategy);
		newState.targetRooms = newState.targetRooms.filter(
			(id) =>
				id !== state.currentRoom && (!oldTargets.includes(id) || state.targetRooms.includes(id)),
		);
	}
	newState.plannedRoute = keepProgress
		? computeRouteFrom(newState, anchor, state.strategy)
		: computeRoute(newState, state.strategy);

	return newState;
}

/**
 * The locked forward edges of every golden-door room — see the golden-door note
 * in `loadLayout` for what "forward" means and why the door's key-holding
 * neighbour is exempt.
 *
 * Derived, never accumulated, so that entering the plaza can rebuild it from
 * scratch. A lab tool is used for run after run against the SAME daily layout,
 * and the locks are consumed as the player walks: leaving them to `loadLayout`
 * alone (called once when the layout is fetched, then only at the midnight
 * rollover) meant run 2 onward routed with an empty lock set and no golden-door
 * awareness at all — straight to the trial, no key fetch. The timer overlay's
 * `has_golden_door` flag reads the same field and went false with it.
 */
function deriveLockedDoors(
	rooms: LabLayoutRoom[],
	adjacency: Map<string, string[]>,
	roomById: Map<string, LabLayoutRoom>,
): [string, string][] {
	const startRoomId = rooms[0]?.id;
	const distFromStart = startRoomId
		? bfsDistances(adjacency, startRoomId)
		: new Map<string, number>();

	const lockedDoors: [string, string][] = [];
	for (const room of rooms) {
		if (!room.contents.some((c) => c.toLowerCase().includes('golden-door'))) continue;

		const doorDist = distFromStart.get(room.id) ?? 0;
		const keyNeighbors = new Set<string>();
		for (const neighborId of adjacency.get(room.id) ?? []) {
			const neighbor = roomById.get(neighborId);
			if (neighbor?.contents.some((c) => c.toLowerCase().includes('golden-key'))) {
				keyNeighbors.add(neighborId);
			}
		}

		for (const neighborId of adjacency.get(room.id) ?? []) {
			if (keyNeighbors.has(neighborId)) continue;
			const neighborDist = distFromStart.get(neighborId);
			// Lock only forward edges — neighbor strictly deeper from start than door.
			if (neighborDist === undefined || neighborDist <= doorDist) continue;
			const pair: [string, string] = [room.id, neighborId].sort() as [string, string];
			if (!lockedDoors.some(([a, b]) => a === pair[0] && b === pair[1])) {
				lockedDoors.push(pair);
			}
		}
	}
	return lockedDoors;
}

/**
 * Every room's connections, directions normalized onto its preset's doors.
 * Port of upstream loadConnectionMatrix (labyrinthdata.cpp:228-290) followed by
 * normalizeDoorDirections (:88-109).
 *
 * Connections: `deriveConnections`. A room with no preset keeps its
 * directions as the layout gives them.
 *
 * Preset: `resolvePreset`.
 */
function deriveExitDirections(
	rooms: LabLayoutRoom[],
	sectionFirstRooms: Set<string>,
): Map<string, RoomConnection[]> {
	const connections = deriveConnections(rooms, sectionFirstRooms);
	const normalized = new Map<string, RoomConnection[]>();
	for (const room of rooms) {
		const preset = resolvePreset(room);
		const own = connections.get(room.id)!;
		normalized.set(room.id, preset ? normalizeDirections(own, preset.doorLocations) : own);
	}
	return normalized;
}

/**
 * Every room's connections as the layout gives them, before normalization
 * (upstream loadConnectionMatrix, labyrinthdata.cpp:228-290): the room's own
 * non-'C' exits; a '' (unknown) reverse for each neighbour that exits into it
 * when it has no exit of its own back, except a trial's exit into a section's
 * first room; then its 'C' exits.
 */
function deriveConnections(
	rooms: LabLayoutRoom[],
	sectionFirstRooms: Set<string>,
): Map<string, RoomConnection[]> {
	const connections = new Map<string, RoomConnection[]>();
	for (const room of rooms) {
		connections.set(
			room.id,
			Object.entries(room.exits)
				.filter(([direction]) => direction !== 'C')
				.map(([direction, roomId]) => ({ roomId, direction })),
		);
	}
	for (const room of rooms) {
		for (const [direction, targetId] of Object.entries(room.exits)) {
			if (direction === 'C') continue;
			if (isTrialRoom(room) && sectionFirstRooms.has(targetId)) continue;
			const target = connections.get(targetId);
			if (!target || target.some((c) => c.roomId === room.id)) continue;
			target.push({ roomId: room.id, direction: '' });
		}
	}
	for (const room of rooms) {
		for (const [direction, roomId] of Object.entries(room.exits)) {
			if (direction === 'C') connections.get(room.id)!.push({ roomId, direction });
		}
	}
	return connections;
}

const isTrialRoom = (room: LabLayoutRoom) => room.name.toLowerCase() === "aspirant's trial";

/**
 * Rooms that open a section: the lab entrance, plus each trial's forward exit.
 *
 * NOT "the next room in the array after a trial" — poelab regularly lists a
 * side room of the CURRENT section after that section's trial, and taking it as
 * the next section's start misfiles rooms. The damage is real: on
 * 2018-01-09_merciless the planner routed 6>8>7>8>7>9, walking back into a
 * beaten Izaro, and on 2018-01-09_uber a misfiled room dropped a golden-door
 * lock from `sectionLocks` and sent the player through the door with no key.
 * Array order disagreed with the trials' own exits on all 8 sample layouts.
 *
 * LabCompass reads the boundary the same way (labyrinthdata.cpp:292-322) and
 * likewise keeps sections as contiguous index ranges — only the cut points come
 * from exits.
 */
function computeSectionFirstRooms(rooms: LabLayoutRoom[]): Set<string> {
	const indexOf = new Map(rooms.map((r, i) => [r.id, i]));
	const first = new Set<string>();

	// Seed with the lab entrance. Skip a leading trial: some layouts (and our
	// test fixtures) model the Aspirant's Plaza as a trial-named room, and the
	// plaza opens nothing.
	const entrance = rooms.find((r) => !isTrialRoom(r));
	if (entrance) first.add(entrance.id);

	for (const room of rooms) {
		if (!isTrialRoom(room)) continue;
		const trialIdx = indexOf.get(room.id)!;

		// Only a FORWARD exit opens a section. Sections are contiguous index
		// ranges, so an exit pointing back up the array cannot start one —
		// treating it as a boundary would carve a non-contiguous section.
		//
		// A trial with two forward exits has two doors into ONE next section, not
		// two sections, so only the earliest opens it. (Upstream rejects such a
		// layout outright, requiring exactly three first rooms —
		// labyrinthdata.cpp:310. No sample poelab layout has one.)
		let opener = Infinity;
		for (const [direction, targetId] of Object.entries(room.exits)) {
			if (direction === 'C') continue;
			const targetIdx = indexOf.get(targetId);
			if (targetIdx === undefined || targetIdx <= trialIdx) continue;
			opener = Math.min(opener, targetIdx);
		}
		if (opener !== Infinity) first.add(rooms[opener].id);
	}

	return first;
}

function detectSections(rooms: LabLayoutRoom[], sectionFirstRooms: Set<string>): LabSection[] {
	// A section spans the array from its first room up to the next section's
	// first room. Within that window the trial is the section end WHEREVER it
	// sits — it is not always last (2018-01-09_merciless: window 5..8, trial 7,
	// side room 8 trailing it).
	const starts: number[] = [];
	for (let i = 0; i < rooms.length; i++) {
		if (sectionFirstRooms.has(rooms[i].id)) starts.push(i);
	}
	const sections: LabSection[] = [];
	for (let s = 0; s < starts.length; s++) {
		const from = starts[s];
		const to = s + 1 < starts.length ? starts[s + 1] : rooms.length;
		const window = rooms.slice(from, to);

		// A window with no trial is the tail after the final Izaro (or a malformed
		// import). Absorb it into the previous section rather than inventing a
		// section with no end — a phantom section would route back to a trial the
		// player has already beaten.
		const trial = window.find(isTrialRoom);
		if (!trial) {
			if (sections.length > 0) {
				sections[sections.length - 1].roomIds.push(...window.map((r) => r.id));
			}
			continue;
		}

		sections.push({
			roomIds: window.filter((r) => !isTrialRoom(r)).map((r) => r.id),
			startRoom: rooms[from].id,
			endRoom: trial.id,
		});
	}

	return sections;
}

// --- Event handling ---

export function handleNavEvent(state: NavState, event: NavEvent): NavState {
	switch (event.type) {
		case 'PlazaEntered': {
			// Re-arm the doors: this is a NEW run against the same daily layout, and
			// the previous run consumed the locks it walked through.
			const rearmed: NavState = {
				...state,
				inLab: true,
				finished: false,
				currentRoom: null,
				possibleRooms: new Set(),
				previousRoom: null,
				goldenKeys: 0,
				portalRooms: new Set(),
				lockedDoors: state.layout
					? deriveLockedDoors(state.layout.rooms, state.adjacency, state.roomById)
					: state.lockedDoors,
			};
			rearmed.targetRooms = getTargetRooms(rearmed, state.strategy);
			rearmed.plannedRoute = computeRoute(rearmed, state.strategy);
			return rearmed;
		}

		case 'RoomChanged': {
			if (!state.layout) return state;

			const matchingRooms = state.layout.rooms
				.filter((r) => r.name.toLowerCase() === event.name.toLowerCase())
				.map((r) => r.id);

			if (matchingRooms.length === 0) return state;

			let candidates: string[];

			// Priority 1: prefer the next planned room if it matches and is adjacent
			if (
				state.currentRoom &&
				state.plannedRoute.length >= 2 &&
				matchingRooms.includes(state.plannedRoute[1]) &&
				state.adjacency.get(state.currentRoom)?.includes(state.plannedRoute[1])
			) {
				candidates = [state.plannedRoute[1]];
			}
			// Priority 2: intersect with rooms connected to current position
			else if (state.currentRoom) {
				const connected = state.adjacency.get(state.currentRoom) ?? [];
				candidates = matchingRooms.filter((id) => connected.includes(id));
				if (candidates.length === 0) {
					// No NEIGHBOUR carries this name. If the room we are standing in
					// does, the event is a re-entry announcement for that same room —
					// the player has not moved, so neither does the tracker.
					//
					// Falling through to the whole-layout fallback made this actively
					// wrong: 2026-08-01 Cruel names both room 6 (section 2) and room 8
					// (section 3) "sepulchre halls", and neither of 8's neighbours (9,
					// 10) shares the name. A repeat announcement while standing in 8
					// therefore reached the fallback, and the since-removed
					// "exclude the current room" rule then left room 6 as the only
					// candidate — teleporting the marker back across a beaten Izaro
					// and re-planning the route from the wrong section.
					if (matchingRooms.includes(state.currentRoom)) return state;

					// Neither a neighbour nor where we stand: the tracked position and
					// the game disagree, and nothing in the event says which of the
					// same-named rooms is meant. Say so — drop to "lost" with the
					// matches as possibilities, and let the next event re-acquire via
					// the planned route (Priority 3).
					//
					// Guessing from the whole layout is what teleported the marker
					// across beaten Izaros: a single distant match was taken as
					// confirmed, and the route was then re-planned from that section.
					return { ...state, currentRoom: null, possibleRooms: new Set(matchingRooms) };
				}
			}
			// Priority 3: no tracked position — entering from the plaza, or
			// re-acquiring after the position was dropped. Pick the earliest
			// matching room on the planned route to disambiguate duplicate names.
			else {
				const firstOnRoute = state.plannedRoute.find((id) => matchingRooms.includes(id));
				candidates = firstOnRoute ? [firstOnRoute] : matchingRooms;
			}

			// Priority 4: prefer forward movement — if exactly one candidate has a
			// higher x than current room, pick it. Multiple forward candidates
			// remain ambiguous.
			if (candidates.length > 1) {
				const withX = candidates
					.map((id) => ({ id, x: parseFloat(state.roomById.get(id)?.x ?? '0') }))
					.sort((a, b) => b.x - a.x);
				// If current room exists, prefer rooms further forward than it
				if (state.currentRoom) {
					const currentX = parseFloat(state.roomById.get(state.currentRoom)?.x ?? '0');
					const forward = withX.filter((r) => r.x > currentX);
					if (forward.length === 1) candidates = [forward[0].id];
				}
			}

			const newState = { ...state };
			newState.possibleRooms = new Set(candidates);

			if (candidates.length === 1) {
				const confirmedId = candidates[0];
				newState.previousRoom = state.currentRoom;
				newState.currentRoom = confirmedId;

				// Golden key pickup. Capped at one: a run holds at most one golden
				// key, so re-entering the pocket must not count a second. Routing
				// reads this counter now, and the crossing below decides what to
				// unlock by it, so an inflated count would survive the spend and
				// leave routing believing a door it never opened is open.
				const room = state.roomById.get(confirmedId);
				if (room?.contents.some((c) => c.toLowerCase().includes('golden-key'))) {
					newState.goldenKeys = Math.min(1, state.goldenKeys + 1);
				}

				// Golden door unlock (crossing between locked pair).
				// The pair is (room we just left, room we entered) — that is
				// state.currentRoom, NOT state.previousRoom, which is already one
				// room further back and would clear a door we never walked through
				// while leaving the one we did still locked.
				//
				// What gets unlocked depends on whether a key was actually spent.
				//
				// `lockedDoors` is not a set of doors. It is an over-approximation of
				// WHICH ONE exit of the door room is the door — poelab leaves
				// content_directions empty, so every forward exit is locked and only
				// one of them is real.
				//
				//   KEY IN HAND: the run's one door is now open, so every pair of that
				//   door room is moot. Clearing only the pair walked left the siblings
				//   armed against a spent key, and stepping back into the door room
				//   re-planned a trip to the already-looted key pocket.
				//
				//   NO KEY: the player just walked through it, so that pair was never
				//   the door. Drop it and leave the siblings armed — this crossing is
				//   evidence that NARROWS the candidate set. Clearing the lot here
				//   instead routed 2026-04-05 Uber through the real golden door with no
				//   key, after a keyless step from room 1 to room 3.
				if (state.currentRoom) {
					const pair = [state.currentRoom, confirmedId].sort() as [string, string];
					const doorIdx = state.lockedDoors.findIndex(
						([a, b]) => a === pair[0] && b === pair[1],
					);
					if (doorIdx >= 0) {
						const doorRoom =
							state.goldenKeys > 0
								? pair.find((id) =>
										state.roomById
											.get(id)
											?.contents.some((c) => c.toLowerCase().includes('golden-door')),
									)
								: undefined;
						newState.lockedDoors = doorRoom
							? state.lockedDoors.filter(([a, b]) => a !== doorRoom && b !== doorRoom)
							: state.lockedDoors.filter((_, i) => i !== doorIdx);
						newState.goldenKeys = Math.max(0, newState.goldenKeys - 1);
					}
				}

				// Remove from targets
				newState.targetRooms = state.targetRooms.filter((id) => id !== confirmedId);

				// Recompute remaining route from current position
				newState.plannedRoute = computeRouteFrom(newState, confirmedId, state.strategy);
			} else {
				newState.currentRoom = null;
			}

			return newState;
		}

		case 'PortalSpawned': {
			if (!state.currentRoom) return state;
			const portalRooms = new Set(state.portalRooms);
			portalRooms.add(state.currentRoom);
			return { ...state, portalRooms };
		}

		case 'LabFinished':
			return { ...state, finished: true };

		case 'LabExited':
			return {
				...state,
				inLab: false,
				finished: false,
				currentRoom: null,
				possibleRooms: new Set(),
				previousRoom: null,
				goldenKeys: 0,
				portalRooms: new Set(),
			};

		default:
			return state;
	}
}

// --- Routing ---

function getTargetRooms(state: NavState, strategy: RouteStrategy): string[] {
	if (!state.layout) return [];
	const targets: string[] = [];
	for (const room of state.layout.rooms) {
		if (room.name.toLowerCase() === "aspirant's trial") continue;
		const contentsLower = room.contents.map((c) => c.toLowerCase());
		switch (strategy) {
			case 'shortest':
			case 'darkshrines-on-route':
				// Neither takes mandatory targets: both walk the cheapest route and
				// differ only in whether a darkshrine breaks an exact tie.
				break;
			case 'darkshrines':
				if (contentsLower.includes('darkshrine')) targets.push(room.id);
				break;
			case 'darkshrines-argus':
				if (contentsLower.includes('darkshrine') || contentsLower.includes('argus'))
					targets.push(room.id);
				break;
			case 'everything':
				if (room.contents.length > 0) targets.push(room.id);
				break;
			default: {
				// Exhaustiveness guard: a new RouteStrategy without a case here
				// would otherwise fall through to "no targets" silently, which is a
				// plausible behaviour and so invisible to tests. This makes it a
				// compile error instead.
				const unhandled: never = strategy;
				throw new Error(`unhandled route strategy: ${unhandled}`);
			}
		}
	}
	return targets;
}

export function computeRoute(state: NavState, strategy: RouteStrategy): string[] {
	if (!state.layout || state.sections.length === 0) return [];
	const firstRoom = state.layout.rooms[0];
	if (!firstRoom) return [];
	return computeRouteFrom(state, firstRoom.id, strategy);
}

/**
 * Adjacency with the section's trial as a SINK: it keeps its inbound edges but
 * has no outbound ones, so a route can END there and never pass THROUGH it.
 *
 * Entering Izaro's room starts the fight; the router must not treat it as a
 * corridor. It otherwise does: the trial costs 5 against 9-22 for a real room,
 * making it the cheapest node in the lab and an attractive shortcut between any
 * two rooms that both touch it. 2018-01-09_uber routed 14>15>16>15 — into
 * Izaro, out to a darkshrine, back into Izaro.
 *
 * Only the CURRENT section's trial is sunk; earlier trials keep their edges and
 * stay walkable. That is enough for real layouts — none has a room-to-room edge
 * across sections, and none has a section-start room declaring an exit back into
 * the previous trial — so an explicit restrict-to-section-rooms filter was tried
 * and dropped as unreachable. A hand-edited layout with either shape could still
 * route back through an earlier trial.
 */
function sectionAdjacency(state: NavState, section: LabSection): Map<string, string[]> {
	const scoped = new Map(state.adjacency);
	scoped.set(section.endRoom, []);
	return scoped;
}

function computeRouteFrom(state: NavState, fromRoom: string, strategy: RouteStrategy): string[] {
	if (!state.layout || state.sections.length === 0) return [];

	const route: string[] = [];
	const targets = state.targetRooms;
	const preferShrines = prefersDarkshrines(strategy);

	// Find which section the fromRoom belongs to.
	//
	// `roomIds` excludes trials, so a player standing IN a trial room matches no
	// section. Left to fall back to section 0, that routed them from the trial
	// they had just beaten all the way back to an earlier section's start and in
	// through the SAME trial again — and because RoomChanged trusted
	// plannedRoute[1] first, the next room they walked into was then
	// misidentified. Beating Izaro puts the player at the START of the next
	// section, so match the trial as an end room and continue past it.
	let startSectionIdx = 0;
	for (let i = 0; i < state.sections.length; i++) {
		if (state.sections[i].roomIds.includes(fromRoom)) {
			startSectionIdx = i;
			break;
		}
		if (state.sections[i].endRoom === fromRoom) {
			// Standing in the final trial means the lab is done: startSectionIdx
			// runs past the last section and the loop below yields no route.
			startSectionIdx = i + 1;
			break;
		}
	}

	for (let i = startSectionIdx; i < state.sections.length; i++) {
		const section = state.sections[i];
		const start = i === startSectionIdx ? fromRoom : section.startRoom;
		const end = section.endRoom;
		const sectionTargets = targets.filter((t) => section.roomIds.includes(t));

		const sectionAdj = sectionAdjacency(state, section);

		// Golden door handling: if route must cross a locked door, split into
		// pre-key (unlocked adjacency) and post-key (door open) phases.
		const goldenRoute = routeWithGoldenDoor(state, section, start, end, sectionTargets, sectionAdj, preferShrines);
		const sectionRoute = goldenRoute ?? bestRouteThroughTargets(
			sectionAdj,
			start,
			end,
			sectionTargets,
			state.roomById,
			preferShrines,
		);
		// Avoid duplicate room at section boundaries
		if (route.length > 0 && sectionRoute.length > 0 && route[route.length - 1] === sectionRoute[0]) {
			route.push(...sectionRoute.slice(1));
		} else {
			route.push(...sectionRoute);
		}
	}

	return route;
}

/**
 * Golden door routing rules:
 *
 *  1. The golden key room is ALWAYS a mandatory routing target when a golden
 *     door exists in the section — the key opens the door and gives access
 *     to the treasure chest at the end.
 *  2. Exception: if a secret passage (or other alternate path) reaches the
 *     section end without crossing the golden door, the key is skipped and
 *     the bypass route is used instead.
 *  3. When routing through the key, the path is split into two phases:
 *       Phase 1: start → key room (using unlocked adjacency only)
 *       Phase 2: key room → end   (using full adjacency, door now open)
 *  4. If the door room and key room are different, Phase 2 includes the door
 *     room as a mandatory waypoint so the player backtracks through it.
 *
 * GAME INVARIANT: a lab run contains AT MOST ONE golden door — not one per
 * section, one in total. Taking the first matching key room and door room and
 * hardcoding a single two-phase route is therefore complete, not a simplifying
 * assumption to be generalised later. (LabCompass solves N doors generically by
 * folding key state into its search; that generality is unreachable in practice.)
 *
 * A KEY ALREADY IN HAND ends all of this. The rules above answer "how do I get
 * through a door I cannot open yet" — once the key is picked up there is no such
 * door, so the section routes normally. Deriving the answer from `lockedDoors`
 * alone and ignoring `goldenKeys` meant every re-plan re-derived "go fetch the
 * key": stepping back into the door room out of a dead-end key pocket pointed
 * the player straight back into the pocket they had just emptied, and kept
 * pointing there until they ignored the compass. Measured on 61 of the 203
 * layouts in production — every one whose key sits in a pocket off the door
 * room. (2026-07-31 Merciless is not among them: its key and door share a room,
 * so there is no pocket to send anyone back into.)
 *
 * RETURN CONTRACT — the two empty-ish returns mean opposite things:
 *   null → no locked door blocks this section; the caller routes normally.
 *   []   → a locked door DOES block it and no legal route exists. The caller
 *          must treat this as final. It previously returned null here too, which
 *          made the caller re-route on full adjacency — and full adjacency
 *          ignores `lockedDoors`, so the planner confidently marched the player
 *          through a golden door it knew was locked, with no key. Failing closed
 *          matches upstream, where an unreachable key simply means no search
 *          state ever reaches the trial (navigationdata.cpp:52-114).
 */
function routeWithGoldenDoor(
	state: NavState,
	section: LabSection,
	start: string,
	end: string,
	targets: string[],
	sectionAdj: Map<string, string[]>,
	preferShrines: boolean,
): string[] | null {
	if (state.lockedDoors.length === 0) return null;
	if (state.goldenKeys > 0) return null;

	// Find locked doors in this section. Include endRoom (trial) — a golden
	// door can connect directly to the trial, and endRoom is not in roomIds.
	const sectionSet = new Set([...section.roomIds, section.endRoom]);
	const sectionLocks = state.lockedDoors.filter(
		([a, b]) => sectionSet.has(a) && sectionSet.has(b),
	);
	if (sectionLocks.length === 0) return null;

	// Build adjacency without golden door edges
	const unlockedAdj = new Map<string, string[]>();
	for (const [roomId, neighbors] of sectionAdj) {
		unlockedAdj.set(roomId, neighbors.filter((n) => {
			const pair = [roomId, n].sort();
			return !sectionLocks.some(([a, b]) => a === pair[0] && b === pair[1]);
		}));
	}

	// Check if a route through all targets to the end exists WITHOUT crossing locked doors.
	// If so, use it directly — don't return null, because the caller would use full adjacency
	// which might find a "shorter" path through the locked door the player can't open.
	//
	// The bypass is only viable if EVERY target is reachable without the door.
	// bestRouteThroughTargets drops targets it cannot reach, so calling it blind
	// here would report success for a route that skipped a target sitting behind
	// the door — abandoning both the target and the key it needed.
	const bypassSkipsATarget = targets.some(
		(t) => cheapestPath(unlockedAdj, start, t, state.roomById, preferShrines).length === 0,
	);
	const bypassRoute = bypassSkipsATarget
		? []
		: bestRouteThroughTargets(unlockedAdj, start, end, targets, state.roomById, preferShrines);
	if (bypassRoute.length > 0) {
		return bypassRoute;
	}

	// Route needs the locked door — find golden key room in this section
	let keyRoom: string | null = null;
	for (const roomId of section.roomIds) {
		const room = state.roomById.get(roomId);
		if (room?.contents.some((c) => c.toLowerCase().includes('golden-key'))) {
			keyRoom = roomId;
			break;
		}
	}

	// No key room in a section a locked door blocks. There is no legal route, so
	// FAIL CLOSED — see the return-contract note in this function's doc comment.
	if (!keyRoom) return [];

	// Phase 1: start → key room, using unlocked adjacency (can't cross door yet).
	// Visit any targets reachable before the door.
	const preKeyTargets = targets.filter((t) => {
		const path = cheapestPath(unlockedAdj, start, t, state.roomById, preferShrines);
		return path.length > 0;
	});
	const keyTargets = preKeyTargets.includes(keyRoom) ? preKeyTargets : [...preKeyTargets, keyRoom];
	const phase1 = bestRouteThroughTargets(unlockedAdj, start, keyRoom, keyTargets.filter(t => t !== keyRoom), state.roomById, preferShrines);

	// Phase 2: key room → end, using full adjacency (door now open).
	// Visit remaining targets. If key room != door room, the player must
	// backtrack through the door room to proceed — add it as a mandatory target.
	const visitedInPhase1 = new Set(phase1);
	const postKeyTargets = targets.filter((t) => !visitedInPhase1.has(t));

	// Find the door room — the room with golden-door content.
	// It appears in all locked pairs. When door and key are in the same room, no backtracking needed.
	let doorRoom: string | null = null;
	for (const roomId of section.roomIds) {
		const room = state.roomById.get(roomId);
		if (room?.contents.some((c) => c.toLowerCase().includes('golden-door'))) {
			doorRoom = roomId;
			break;
		}
	}
	// No `doorRoom !== keyRoom` guard: when they are the same room, phase 2 already
	// STARTS there, so naming it a waypoint is the identity. Two reviews confirmed
	// removing the condition changes no route on any fixture or real layout.
	if (doorRoom && !postKeyTargets.includes(doorRoom)) {
		postKeyTargets.push(doorRoom);
	}

	const phase2 = bestRouteThroughTargets(sectionAdj, keyRoom, end, postKeyTargets, state.roomById, preferShrines);

	// The key is unreachable, or the trial is unreachable even with it. Same as
	// above: no legal route exists, so fail closed rather than let the caller
	// route on full adjacency and march the player through the locked door.
	if (phase1.length === 0 || phase2.length === 0) return [];

	// Merge phases (avoid duplicate key room at boundary)
	return [...phase1, ...phase2.slice(1)];
}

/** Room shape the router needs: name drives cost, contents drive the tiebreak. */
type RoutingRoom = { name: string; contents: string[] };

// --- Room traversal cost ---
//
// Ported from LabCompass (labyrinthdata.cpp:8-26, roomCost() at :172-178).
// "Shortest" means fastest to walk, NOT fewest rooms: a Domain Atrium is a long
// trek and a Sepulchre Path is a few steps, so counting hops equally understates
// the cost of big rooms. Cost is charged on ENTERING a room, so the room the
// player already stands in is free — matching upstream's `length += roomCost(dest)`.
//
// Keys are lowercase and lookups fold case, because poelab ships room names
// lowercase ("estate walkways") while Client.txt reports them title-cased
// ("Estate Walkways") — and the planner imports poelab JSON verbatim. Upstream
// sidesteps this by capitalizing every name on load (labyrinthdata.cpp:196-199);
// we normalise at lookup instead. A case-sensitive table silently prices every
// real imported room as UNKNOWN, which is indistinguishable from hop counting.
// Maps, not object literals: a room named "constructor Path" would otherwise
// find Object.prototype.constructor and slip past an `=== undefined` guard.
const ROOM_PREFIX_COST = new Map<string, number>([
	['sepulchre', 3], ['estate', 5], ['basilica', 7],
	['sanitorium', 8], ['mansion', 9], ['domain', 10],
]);
const ROOM_SUFFIX_COST = new Map<string, number>([
	['path', 6], ['passage', 6], ['walkways', 8], ['halls', 8],
	['annex', 10], ['enclosure', 10], ['crossing', 12], ['atrium', 12],
]);
const TRIAL_ROOM_COST = 5;

// Fallback for a name absent from the tables above (new league room types, or a
// malformed import). Deliberately mid-range rather than 0: a free unknown room
// would ATTRACT every route through it, which is the worse failure. Upstream's
// QHash returns 0 here — we diverge on purpose.
const UNKNOWN_ROOM_COST = 16;

/**
 * Table cost of a room name, or undefined when the name is not in the tables.
 *
 * Kept separate from `roomCost` because UNKNOWN_ROOM_COST is not a distinguishable
 * value: "sanitorium halls" legitimately costs 8+8 = 16, so a caller cannot tell a
 * priced room from an unpriced one by the number alone. Anything that needs to know
 * whether a name is recognised must ask `isRoomNamePriced`, not compare against 16.
 */
function lookupRoomCost(name: string): number | undefined {
	const normalised = name.trim().toLowerCase();
	if (normalised === "aspirant's trial") return TRIAL_ROOM_COST;
	const [prefix, suffix] = normalised.split(/\s+/);
	const prefixCost = ROOM_PREFIX_COST.get(prefix);
	const suffixCost = ROOM_SUFFIX_COST.get(suffix);
	if (prefixCost === undefined || suffixCost === undefined) return undefined;
	return prefixCost + suffixCost;
}

/** Whether the cost tables recognise this room name. */
export function isRoomNamePriced(name: string): boolean {
	return lookupRoomCost(name) !== undefined;
}

/** Traversal cost of entering a room. */
export function roomCost(room: RoutingRoom | undefined): number {
	if (!room) return UNKNOWN_ROOM_COST;
	return lookupRoomCost(room.name) ?? UNKNOWN_ROOM_COST;
}

/**
 * Total cost of walking a route. The starting room is already occupied, so it is
 * free — matching upstream's `length += roomCost(destination)`.
 *
 * Exported for tests only. Every candidate route in a comparison shares the same
 * start room, so charging for it would add the same constant to all of them and
 * could never change which one wins — the invariant has no observable effect on
 * routing, and this is the only seam that can pin it.
 */
export function routeCost(route: string[], roomById: Map<string, RoutingRoom>): number {
	let total = 0;
	for (const roomId of route.slice(1)) total += roomCost(roomById.get(roomId));
	return total;
}

function bestRouteThroughTargets(
	adjacency: Map<string, string[]>,
	start: string,
	end: string,
	targets: string[],
	roomById: Map<string, RoutingRoom>,
	preferShrines: boolean,
): string[] {
	// Drop targets the player cannot actually walk to. Every permutation
	// containing an unreachable target is invalid, so without this filter a
	// single stranded target (e.g. a darkshrine whose only link is a one-way
	// secret passage into it) discards EVERY candidate and the section route
	// collapses to empty — the planner then shows no route at all rather than
	// the route minus the room it can't reach.
	// Both legs matter: a target you can walk INTO but not back OUT of toward the
	// trial (a one-way secret-passage pocket) is just as unusable as an
	// unreachable one, and dropping only it keeps the other targets on the route.
	const reachable = targets.filter(
		(t) =>
			cheapestPath(adjacency, start, t, roomById, preferShrines).length > 0 &&
			cheapestPath(adjacency, t, end, roomById, preferShrines).length > 0,
	);

	if (reachable.length === 0) {
		return cheapestPath(adjacency, start, end, roomById, preferShrines);
	}

	// For small target sets (typically 1-4 per section), try all permutations
	const perms = permutations(reachable);
	const candidates: string[][] = [];

	for (const perm of perms) {
		const waypoints = [start, ...perm, end];
		let route: string[] = [];
		let valid = true;

		for (let i = 0; i < waypoints.length - 1; i++) {
			const segment = cheapestPath(adjacency, waypoints[i], waypoints[i + 1], roomById, preferShrines);
			if (segment.length === 0) {
				valid = false;
				break;
			}
			if (route.length > 0) {
				route.push(...segment.slice(1));
			} else {
				route = segment;
			}
		}

		if (!valid) continue;
		candidates.push(route);
	}

	// Last resort: a reachable target that still can't be sequenced into a route
	// to `end` must not cost the player the route to the trial.
	if (candidates.length === 0) return cheapestPath(adjacency, start, end, roomById, preferShrines);

	return pickCheapestPreferringDarkshrines(candidates, roomById, preferShrines);
}

/**
 * THE tiebreaker chokepoint. Every content-based route preference goes through here.
 *
 * It filters candidates to the MINIMUM cost FIRST, then prefers the one passing
 * through the most darkshrines. Cost always wins; content only ever breaks an
 * exact tie. A caller that hands in mixed-cost candidates therefore cannot cause
 * a detour — the pricier ones are discarded before any score is read.
 *
 * This is deliberately defensive: "shortest strategy points around" has regressed
 * twice, both times because a caller leaked a longer path into a content
 * comparison. Keeping the cost filter here rather than in each caller means a new
 * caller cannot reintroduce it.
 */
function pickCheapestPreferringDarkshrines(
	candidates: string[][],
	roomById: Map<string, RoutingRoom>,
	preferShrines: boolean,
): string[] {
	if (candidates.length === 0) return [];

	const costs = candidates.map((c) => routeCost(c, roomById));
	const minCost = Math.min(...costs);
	const cheapest = candidates.filter((_, i) => costs[i] === minCost);
	if (cheapest.length === 1 || !preferShrines) return cheapest[0];

	let best = cheapest[0];
	let bestScore = routeContentScore(best, roomById);
	for (const candidate of cheapest.slice(1)) {
		const score = routeContentScore(candidate, roomById);
		if (score > bestScore) {
			best = candidate;
			bestScore = score;
		}
	}
	return best;
}

/** Score a route by darkshrines it passes through. Only darkshrines matter for tiebreaking. */
function routeContentScore(route: string[], roomById: Map<string, RoutingRoom>): number {
	let score = 0;
	for (const roomId of route) {
		const room = roomById.get(roomId);
		if (!room) continue;
		if (room.contents.some((c) => c.toLowerCase().includes('darkshrine'))) {
			score += 1;
		}
	}
	return score;
}

/**
 * BFS from `start`, returning shortest-HOP distance to every reachable room.
 *
 * Intentionally unweighted: its only caller measures topological depth to decide
 * which side of a golden door is "forward". That is a graph-structure question,
 * so room traversal cost is irrelevant and would distort it.
 */
function bfsDistances(adjacency: Map<string, string[]>, start: string): Map<string, number> {
	const dist = new Map<string, number>([[start, 0]]);
	const queue: string[] = [start];
	while (queue.length > 0) {
		const current = queue.shift()!;
		const currentDist = dist.get(current)!;
		for (const neighbor of adjacency.get(current) ?? []) {
			if (dist.has(neighbor)) continue;
			dist.set(neighbor, currentDist + 1);
			queue.push(neighbor);
		}
	}
	return dist;
}

/**
 * Cheapest path from `start` to `end` by summed room cost (uniform-cost search).
 *
 * Ties are broken toward darkshrines, and that preference is expressed IN the
 * search comparator rather than by post-filtering finished paths: pop order is
 * (cost ascending, darkshrine count descending), so the first arrival at a room
 * is already the best-scoring of its cheapest prefixes. A strictly cheaper path
 * always outranks a darkshrine-richer one, which is what makes a content-driven
 * detour structurally impossible here.
 *
 * Returns [] when `end` is unreachable.
 */
function cheapestPath(
	adjacency: Map<string, string[]>,
	start: string,
	end: string,
	roomById: Map<string, RoutingRoom>,
	preferShrines: boolean,
): string[] {
	if (start === end) return [start];

	interface Reached { cost: number; score: number; path: string[] }
	const best = new Map<string, Reached>([[start, { cost: 0, score: 0, path: [start] }]]);
	const settled = new Set<string>();
	const frontier: string[] = [start];

	while (frontier.length > 0) {
		// Lab sections are tiny (tens of rooms), so a linear scan for the minimum
		// beats the complexity of a real heap.
		let pickIdx = 0;
		for (let i = 1; i < frontier.length; i++) {
			const a = best.get(frontier[i])!;
			const b = best.get(frontier[pickIdx])!;
			if (a.cost < b.cost || (a.cost === b.cost && a.score > b.score)) pickIdx = i;
		}
		const current = frontier.splice(pickIdx, 1)[0];
		if (settled.has(current)) continue;
		settled.add(current);

		const reached = best.get(current)!;
		if (current === end) return reached.path;

		for (const neighbor of adjacency.get(current) ?? []) {
			if (settled.has(neighbor)) continue;
			const room = roomById.get(neighbor);
			const cost = reached.cost + roomCost(room);
			const isShrine =
				preferShrines && !!room?.contents.some((c) => c.toLowerCase().includes('darkshrine'));
			const score = reached.score + (isShrine ? 1 : 0);
			const known = best.get(neighbor);
			// Cheaper wins outright; at equal cost, more darkshrines wins.
			if (known && !(cost < known.cost || (cost === known.cost && score > known.score))) continue;
			best.set(neighbor, { cost, score, path: [...reached.path, neighbor] });
			if (!known) frontier.push(neighbor);
		}
	}

	return []; // No path found
}

function permutations<T>(arr: T[]): T[][] {
	if (arr.length <= 1) return [arr];
	const result: T[][] = [];
	for (let i = 0; i < arr.length; i++) {
		const rest = [...arr.slice(0, i), ...arr.slice(i + 1)];
		for (const perm of permutations(rest)) {
			result.push([arr[i], ...perm]);
		}
	}
	return result;
}

// --- Query helpers ---

/** Get the exit direction from currentRoom to the next room on the planned route. */
/**
 * The current room's normalized connection to the next room on the planned
 * route, or null when there is no next room. The first one listed for that
 * room wins, as upstream's `connections.first()`.
 */
function nextConnection(state: NavState): RoomConnection | null {
	if (!state.currentRoom || state.plannedRoute.length < 2) return null;

	const currentIdx = state.plannedRoute.indexOf(state.currentRoom);
	if (currentIdx < 0 || currentIdx >= state.plannedRoute.length - 1) return null;

	const nextRoomId = state.plannedRoute[currentIdx + 1];
	return state.exitDirections.get(state.currentRoom)?.find((c) => c.roomId === nextRoomId) ?? null;
}

/**
 * The preset door to the next room on the planned route: normalized at layout
 * load, so a reverse door is known only where it could be deduced. Null when
 * unknown ('') or when there is no next room.
 */
export function getNextDirection(state: NavState): string | null {
	return nextConnection(state)?.direction || null;
}

/** The doors a room on the route is entered and left by. */
export interface RouteDoors {
	/** Preset door, 'C', or null when unknown or there is no previous room. */
	entry: string | null;
	/** Preset door, 'C', or null when unknown or there is no next room. */
	exit: string | null;
}

/**
 * Through which door of `preset` the player enters room `roomId` on `route`,
 * and through which they leave it — the one answer the compass and the room
 * editor both draw. `preset` is any variant of the room, not only the one
 * `resolvePreset` picks; null keeps the layout's own directions, as
 * `NavState.exitDirections` does for a room with no preset.
 *
 * The neighbours are the rooms before and after the first occurrence of
 * `roomId` on the route (`nextConnection` takes the first one too); the room
 * before falls back to `previousRoomId` when the route starts at the room. A
 * room not on the route has neither door. Connections come from `deriveConnections`, normalized onto
 * the variant's doors; with the variant `resolvePreset` picks, the exit equals
 * `getNextDirection`. A door into the first room after a trial is null: the
 * trial gate gives that room no connection back.
 */
export function resolveRouteDoors(
	rooms: LabLayoutRoom[],
	route: string[],
	roomId: string,
	previousRoomId: string | null,
	preset: RoomPreset | null,
): RouteDoors {
	const own = deriveConnections(rooms, computeSectionFirstRooms(rooms)).get(roomId) ?? [];
	const connections = preset ? normalizeDirections(own, preset.doorLocations) : own;
	const doorTo = (neighbourId: string | null | undefined) =>
		(neighbourId != null && connections.find((c) => c.roomId === neighbourId)?.direction) || null;

	const index = route.indexOf(roomId);
	if (index < 0) return { entry: null, exit: null };
	return {
		entry: doorTo(index > 0 ? route[index - 1] : previousRoomId),
		exit: doorTo(route[index + 1]),
	};
}

const OPPOSITE_DIR: Record<string, string> = {
	N: 'S', S: 'N', E: 'W', W: 'E',
	NE: 'SW', SW: 'NE', NW: 'SE', SE: 'NW',
};

/**
 * Every door of every room, keyed by room id — the drawable counterpart of the
 * adjacency built in `loadLayout`, and gated by the same two one-way rules.
 * Directions are the normalized ones (`NavState.exitDirections`), so a door
 * sits at the preset door it was assigned to.
 *
 * A room's OWN exits are its doors — one marker per exit it can be left by,
 * which is what the marker is read for. The reverse door is added in exactly
 * one case: a room that lists no exits at all.
 *
 * poelab exits are DIRECTED and forward-only, so a dead-end branch room carries
 * `exits: {}` — room 3 of the 2026-08-02 Uber layout, for one. Those rooms had
 * no marker whatsoever, though the player walks in and back out through a real
 * door. Deriving the reverse for EVERY connection instead put a marker on both
 * ends of every line, which doubled the markers and buried the one that says
 * where to go next.
 *
 * A reverse door whose direction stays unknown ('') is drawn opposite the
 * neighbour's exit, as before normalization: the graph needs a position, and
 * without it every final trial and preset-less dead end had no marker. Upstream
 * draws no door there; the owner kept the guess (2026-10-13): a marker that can
 * sit 45° off beats no marker. Secret passages ('C') and beaten trial gates
 * never earn a reverse connection in `exitDirections` at all: the game opens
 * neither from the far side.
 */
export function deriveRoomDoors(
	rooms: LabLayoutRoom[],
	exitDirections: Map<string, RoomConnection[]>,
): Map<string, [string, string][]> {
	const normalizedTo = (roomId: string, targetId: string) =>
		exitDirections.get(roomId)?.find((c) => c.roomId === targetId && c.direction !== 'C')?.direction;

	const doors = new Map<string, [string, string][]>();
	for (const room of rooms) {
		doors.set(
			room.id,
			Object.entries(room.exits).map(([direction, targetId]): [string, string] => [
				direction === 'C' ? 'C' : (normalizedTo(room.id, targetId) ?? direction),
				targetId,
			]),
		);
	}

	for (const room of rooms) {
		for (const [direction, targetId] of Object.entries(room.exits)) {
			if (direction === 'C') continue;
			const targetDoors = doors.get(targetId);
			// Only a room with nothing of its own. A room that describes even one
			// exit already shows the marker the player needs.
			if (!targetDoors || targetDoors.length > 0) continue;

			// Only an actual reverse connection: none exists back through a
			// trial gate or a secret passage.
			const reverse = normalizedTo(targetId, room.id);
			if (reverse === undefined) continue;
			const back = reverse || OPPOSITE_DIR[direction];
			if (back) targetDoors.push([back, room.id]);
		}
	}

	return doors;
}

/**
 * Exit text for the next room, e.g. "Northwest Exit — Estate Path". Port of
 * upstream's cascade (DirectionInstructionItem.qml:29-33, inputs from
 * instructionmodel.cpp:56-75): back to the previous room first, with no
 * destination (:39); then a known direction, a secret passage, a trial's unknown
 * door back into its own section ("Opposite Exit"), else "Unmarked Exit".
 */
export function getNextExitText(state: NavState): string | null {
	const connection = nextConnection(state);
	if (!connection) return null;
	const nextRoom = state.roomById.get(connection.roomId);
	if (!nextRoom) return null;

	const dirNames: Record<string, string> = {
		N: 'North', NE: 'Northeast', E: 'East', SE: 'Southeast',
		S: 'South', SW: 'Southwest', W: 'West', NW: 'Northwest',
	};
	const currentRoom = state.roomById.get(state.currentRoom!);
	const opposite =
		currentRoom !== undefined &&
		isTrialRoom(currentRoom) &&
		state.sections.some((s) => s.endRoom === currentRoom.id && s.roomIds.includes(nextRoom.id));

	// Upstream shows no destination for the way back.
	if (connection.roomId === state.previousRoom) return 'Back to Previous Room';

	const label =
		dirNames[connection.direction] ? `${dirNames[connection.direction]} Exit`
		: connection.direction === 'C' ? 'Secret Passage'
		: opposite ? 'Opposite Exit'
		: 'Unmarked Exit';
	return `${label} — ${nextRoom.name}`;
}

/** Get contents for a specific room. */
export function getRoomContents(state: NavState, roomId: string): string[] {
	return state.roomById.get(roomId)?.contents ?? [];
}

/** Toggle a room as a manual target and recompute the route. */
export function toggleTargetRoom(state: NavState, roomId: string): NavState {
	const newState = { ...state };
	if (state.targetRooms.includes(roomId)) {
		newState.targetRooms = state.targetRooms.filter((id) => id !== roomId);
	} else {
		newState.targetRooms = [...state.targetRooms, roomId];
	}
	newState.plannedRoute = replanFrom(newState, state, state.strategy);
	return newState;
}

/** Update the routing strategy and recompute the route. */
export function setStrategy(state: NavState, strategy: RouteStrategy): NavState {
	const newState = { ...state, strategy };
	newState.targetRooms = getTargetRooms(newState, strategy);
	newState.plannedRoute = replanFrom(newState, state, strategy);
	return newState;
}

/**
 * Where a re-plan starts during a run, including when position is lost.
 *
 * Tracked position first, then the head of the route we already had. Falling
 * straight back to the lab entrance is wrong mid-run: RoomChanged re-acquires a
 * dropped position by taking the FIRST route entry matching the announced name
 * (Priority 3), so an entrance-anchored route hands it the earliest same-named
 * room in the lab. On 2026-08-01 Cruel — rooms 6 and 8 both "sepulchre halls" —
 * a strategy poll firing while lost in section 3 would re-acquire at room 6,
 * back across a beaten Izaro. That is the bug the lost state exists to prevent,
 * through a second door.
 *
 * Before the run starts there is nothing to preserve: `plannedRoute` is itself
 * the entrance-anchored route, so its head IS `rooms[0]` and this reduces to the
 * plain re-plan.
 */
function getReplanAnchor(state: NavState): string | undefined {
	return state.currentRoom ?? state.plannedRoute[0];
}

function replanFrom(newState: NavState, state: NavState, strategy: RouteStrategy): string[] {
	const anchor = getReplanAnchor(state);
	return anchor ? computeRouteFrom(newState, anchor, strategy) : computeRoute(newState, strategy);
}
