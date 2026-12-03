import { describe, it, expect } from 'vitest';
import {
	createNavState,
	loadLayout,
	handleNavEvent,
	setStrategy,
	roomCost,
	toggleTargetRoom,
	isRoomNamePriced,
	deriveRoomDoors,
	getNextExitText,
	getNextDirection,
	resolveRouteDoors,
	routeCost,
	type LabLayout,
	type RouteStrategy,
	type NavState,
} from './navigation';
import cruel20260801 from './__fixtures__/poelab-prod-2026-08-01-cruel.json';
import uber20260802 from './__fixtures__/poelab-prod-2026-08-02-uber.json';
import merciless20180109 from './__fixtures__/poelab-2018-01-09-merciless.json';
import uber20260728 from './__fixtures__/poelab-prod-2026-07-28-uber.json';
import uber20261203 from './__fixtures__/poelab-prod-2026-12-03-uber.json';
import { getPresetByAreaCode, resolvePreset } from './room-presets';

/** Graph door markers of a layout, from its normalized connections. */
function doorsOf(layout: LabLayout): Map<string, [string, string][]> {
	return deriveRoomDoors(layout.rooms, loadLayout(createNavState(), layout).exitDirections);
}

/** Build a minimal lab layout for testing. */
function makeLayout(rooms: { id: string; name: string; x: string; exits: Record<string, string>; contents?: string[] }[]): LabLayout {
	return {
		difficulty: 'Uber',
		date: '2026-04-10',
		weapon: 'Sword',
		phase1: '',
		phase2: '',
		trap1: '',
		trap2: '',
		rooms: rooms.map((r) => ({
			...r,
			y: '0',
			areacode: '',
			contents: r.contents ?? [],
		})),
	};
}

/** Helper: process a sequence of events starting from a loaded layout. */
function processEvents(
	layout: LabLayout,
	events: { type: string; name?: string }[],
	strategy?: RouteStrategy,
): NavState {
	let state = loadLayout(createNavState(), layout);
	if (strategy) state = setStrategy(state, strategy);
	for (const event of events) {
		state = handleNavEvent(state, event as any);
	}
	return state;
}

describe('editor secret passage routing', () => {
	it('keep:regression shortens the rebuilt room 6 route through the 8 to 9 passage', () => {
		// Rebuilt from the reported log, not a stored daily layout.
		// Room 8's golden key and room 6's golden door are inferred from the detour.
		const layout = makeLayout([
			{ id: '5', name: "Aspirant's Trial", x: '0', exits: { NE: '6' } },
			{ id: '6', name: 'Sepulchre Atrium', x: '1', contents: ['golden-door'], exits: { NW: '8', NE: '9' } },
			{ id: '8', name: 'Basilica Annex', x: '1', contents: ['golden-key'], exits: {} },
			{ id: '9', name: 'Mansion Passage', x: '2', exits: { NE: '10' } },
			{ id: '10', name: "Aspirant's Trial", x: '3', exits: {} },
		]);
		const loaded = processEvents(layout, [], 'shortest');
		expect(loaded.plannedRoute).toEqual(['5', '6', '8', '6', '9', '10']);
		const paired: LabLayout = {
			...layout,
			rooms: layout.rooms.map((room) => ({
				...room,
				exits: room.id === '8' ? { ...room.exits, C: '9' }
					: room.id === '9' ? { ...room.exits, C: '8' } : { ...room.exits },
			})),
		};
		const reloaded = loadLayout(loaded, paired);
		expect(reloaded.plannedRoute).toEqual(['5', '6', '8', '9', '10']);
	});
});

describe('Reload during the December 3 Uber run', () => {
	const layout = uber20261203 as unknown as LabLayout;

	function walkToRoom12(): NavState {
		return processEvents(layout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },
			{ type: 'RoomChanged', name: 'Basilica Halls' },
			{ type: 'RoomChanged', name: "Aspirant's Trial" },
			{ type: 'RoomChanged', name: 'Domain Path' },
			{ type: 'RoomChanged', name: 'Sanitorium Atrium' },
			{ type: 'RoomChanged', name: "Aspirant's Trial" },
			{ type: 'RoomChanged', name: 'Sepulchre Passage' },
			{ type: 'RoomChanged', name: 'Sanitorium Halls' },
		], 'darkshrines-on-route');
	}

	it('keep:regression continues the Uber route from room 12 across a same-layout reload', () => {
		const inRoom12 = walkToRoom12();
		expect(inRoom12.currentRoom, 'arrange: expected to reach room 12').toBe('12');

		const reloaded = loadLayout(inRoom12, { ...layout });
		expect(reloaded.currentRoom).toBe('12');
		expect(reloaded.plannedRoute).toEqual(['12', '14', '16']);

		const onward = handleNavEvent(reloaded, { type: 'RoomChanged', name: 'Basilica Halls' });
		expect(onward.currentRoom).toBe('14');
		expect(onward.plannedRoute).toEqual(['14', '16']);
	});

	it('keep:critical picks the adjacent Basilica Halls so a stale route cannot send the player to an earlier section', () => {
		const inRoom12 = walkToRoom12();
		expect(inRoom12.currentRoom, 'arrange: expected to reach room 12').toBe('12');

		const onward = handleNavEvent({ ...inRoom12, plannedRoute: ['1', '3'] }, {
			type: 'RoomChanged',
			name: 'Basilica Halls',
		});
		expect(onward.currentRoom).toBe('14');
	});

	it('keep:critical drops the position when neither Basilica Halls is adjacent so the route cannot restart from the wrong section', () => {
		const inRoom11 = handleNavEvent(walkToRoom12(), { type: 'RoomChanged', name: 'Sepulchre Passage' });
		expect(inRoom11.currentRoom, 'arrange: expected to return to room 11').toBe('11');

		const lost = handleNavEvent({ ...inRoom11, plannedRoute: ['1', '3'] }, {
			type: 'RoomChanged',
			name: 'Basilica Halls',
		});
		expect(lost.currentRoom).toBeNull();
	});

	it('keep:critical clears yesterday’s position on a different date so the new layout starts at the entrance', () => {
		const inRoom12 = walkToRoom12();
		expect(inRoom12.currentRoom, 'arrange: expected to reach room 12').toBe('12');

		const nextDay = { ...layout, date: '2026-12-04' };
		const reloaded = loadLayout(inRoom12, nextDay);
		expect(reloaded).toMatchObject({
			currentRoom: null,
			previousRoom: null,
			possibleRooms: new Set<string>(),
			plannedRoute: loadLayout(createNavState(), nextDay).plannedRoute,
		});
	});
});

describe('RoomChanged disambiguation', () => {
	// Layout with two rooms named "Basilica Halls" — a common lab pattern.
	//
	//   Plaza → Room1(Basilica Halls, x=1) → Room2(Basilica Halls, x=2) → Trial
	//
	const duplicateNameLayout = makeLayout([
		{ id: 'plaza', name: "Aspirant's Trial", x: '0', exits: { E: 'room1' } },
		{ id: 'room1', name: 'Basilica Halls', x: '1', exits: { W: 'plaza', E: 'room2' } },
		{ id: 'room2', name: 'Basilica Halls', x: '2', exits: { W: 'room1', E: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '3', exits: { W: 'room2' } },
	]);

	it('should resolve first entry to the room connected to start', () => {
		const state = processEvents(duplicateNameLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Basilica Halls' },
		]);
		// From plaza, only room1 is connected
		expect(state.currentRoom).toBe('room1');
	});

	it('should follow the planned route to the next same-named room', () => {
		const state = processEvents(duplicateNameLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Basilica Halls' },  // → room1
			{ type: 'RoomChanged', name: 'Basilica Halls' },  // → room2 (not room1 again)
		]);
		expect(state.currentRoom).toBe('room2');
	});

	it('should not lose track when same name appears consecutively', () => {
		const state = processEvents(duplicateNameLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Basilica Halls' },
			{ type: 'RoomChanged', name: 'Basilica Halls' },
		]);
		// currentRoom must not be null — that was the bug
		expect(state.currentRoom).not.toBeNull();
	});

	// Layout with duplicate names that are NOT adjacent (branching).
	//
	//   Plaza → A(Estate Walkways, x=1) → B(Domain Crossing, x=2) → C(Estate Walkways, x=3) → Trial
	//
	const nonAdjacentDuplicateLayout = makeLayout([
		{ id: 'plaza', name: "Aspirant's Trial", x: '0', exits: { E: 'a' } },
		{ id: 'a', name: 'Estate Walkways', x: '1', exits: { W: 'plaza', E: 'b' } },
		{ id: 'b', name: 'Domain Crossing', x: '2', exits: { W: 'a', E: 'c' } },
		{ id: 'c', name: 'Estate Walkways', x: '3', exits: { W: 'b', E: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '4', exits: { W: 'c' } },
	]);

	it('should resolve non-adjacent duplicates via adjacency', () => {
		const state = processEvents(nonAdjacentDuplicateLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // → a (connected to plaza)
			{ type: 'RoomChanged', name: 'Domain Crossing' },  // → b
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // → c (connected to b, not a)
		]);
		expect(state.currentRoom).toBe('c');
	});

	// 2026-08-01 Cruel, the layout that produced the bug: rooms 6 (section 2) and
	// 8 (section 3) are both "sepulchre halls", one beaten Izaro apart, and 8's
	// neighbours (9 "sepulchre passage", 10 "domain crossing") share neither name.
	const sameNameAcrossTrialLayout = cruel20260801 as LabLayout;

	/** Walk the real layout from the plaza to room 8, the first room past Izaro 2. */
	function walkToRoom8(): NavState {
		return processEvents(sameNameAcrossTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'estate walkways' },   // → 1
			{ type: 'RoomChanged', name: 'sepulchre passage' }, // → 2
			{ type: 'RoomChanged', name: "aspirant's trial" },  // → 3  (Izaro 1)
			{ type: 'RoomChanged', name: 'domain walkways' },   // → 4
			{ type: 'RoomChanged', name: 'sepulchre halls' },   // → 6
			{ type: 'RoomChanged', name: "aspirant's trial" },  // → 7  (Izaro 2)
			{ type: 'RoomChanged', name: 'sepulchre halls' },   // → 8
		]);
	}

	it('should leave Izaro for the same-named room ahead, not the one behind', () => {
		const state = walkToRoom8();
		expect(state.currentRoom).toBe('8');
	});

	it('should stay put when the current room re-announces its own name', () => {
		const inRoom8 = walkToRoom8();
		expect(inRoom8.currentRoom, 'arrange: expected to be standing in room 8').toBe('8');

		const reannounced = handleNavEvent(inRoom8, {
			type: 'RoomChanged',
			name: 'sepulchre halls',
		});

		// Was: the marker jumped back to room 6, across a beaten Izaro, and the
		// route was re-planned from section 2.
		expect(reannounced.currentRoom).toBe('8');
		expect(reannounced.plannedRoute).toEqual(inRoom8.plannedRoute);
	});

	it('should drop the position when the announced room is neither a neighbour nor the current one', () => {
		const inRoom8 = walkToRoom8();

		// "domain walkways" is room 4, two sections back and not adjacent to 8.
		// Was: taken as confirmed because it was the only match, teleporting the
		// marker across two beaten Izaros.
		const stray = handleNavEvent(inRoom8, { type: 'RoomChanged', name: 'domain walkways' });

		expect(stray.currentRoom).toBeNull();
		expect([...stray.possibleRooms]).toEqual(['4']);
	});

	it('should re-acquire an ambiguous name from the route that survived the drop', () => {
		const lost = handleNavEvent(walkToRoom8(), { type: 'RoomChanged', name: 'domain walkways' });
		expect(lost.plannedRoute[0], 'arrange: route should still start at room 8').toBe('8');

		const reacquired = handleNavEvent(lost, { type: 'RoomChanged', name: 'sepulchre halls' });

		// Both 6 and 8 carry the name and 6 is listed first, so first-match would
		// answer 6. Only the surviving route picks the room we are actually in.
		expect(reacquired.currentRoom).toBe('8');
	});

	it('should stay lost when the announced name is ambiguous and off-route', () => {
		const lost = handleNavEvent(walkToRoom8(), { type: 'RoomChanged', name: 'domain walkways' });

		// "sepulchre passage" is rooms 2 and 9; neither is on the route [8,10,12],
		// and with no tracked position there is nothing to break the tie.
		const stillLost = handleNavEvent(lost, { type: 'RoomChanged', name: 'sepulchre passage' });

		expect(stillLost.currentRoom).toBeNull();
		expect([...stillLost.possibleRooms].sort()).toEqual(['2', '9']);
	});

	it('should keep re-planning anchored to the route while the position is lost', () => {
		const lost = handleNavEvent(walkToRoom8(), { type: 'RoomChanged', name: 'domain walkways' });

		// The overlays poll compass settings every 2s and re-apply the strategy.
		// Was: with no current room this re-planned from the lab entrance, and the
		// next "sepulchre halls" then re-acquired at room 6 — back across Izaro 2.
		const repolled = setStrategy(lost, 'shortest');

		expect(repolled.plannedRoute[0]).toBe('8');
		expect(handleNavEvent(repolled, { type: 'RoomChanged', name: 'sepulchre halls' }).currentRoom).toBe('8');
	});
});

describe('Golden door routing', () => {
	// Layout where the golden door connects directly to the trial room.
	// The key room is a dead-end branch from the door room.
	//
	//   r1 ─── door(golden-door) ─── trial
	//             │
	//           key(golden-key)
	//
	const goldenDoorToTrialLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'door' } },
		{ id: 'door', name: 'Mansion Atrium', x: '1', exits: { N: 'key', E: 'trial' }, contents: ['golden-door'] },
		{ id: 'key', name: 'Basilica Annex', x: '1.5', exits: {}, contents: ['golden-key'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should route through golden key room when golden door connects to trial', () => {
		const state = loadLayout(createNavState(), goldenDoorToTrialLayout);
		// Route must visit the key room before reaching the trial
		expect(state.plannedRoute).toContain('key');
		const keyIdx = state.plannedRoute.indexOf('key');
		const trialIdx = state.plannedRoute.indexOf('trial');
		expect(keyIdx).toBeLessThan(trialIdx);
	});

	it('should backtrack through door room after picking up golden key', () => {
		const state = loadLayout(createNavState(), goldenDoorToTrialLayout);
		// Route: r1 → door → key → door → trial
		expect(state.plannedRoute).toEqual(['r1', 'door', 'key', 'door', 'trial']);
	});

	// Layout where a secret passage bypasses the golden door entirely.
	//
	//   r1 ─── door(golden-door) ─── trial
	//    │         │                   │
	//    └── shortcut ─────────────────┘
	//             key(golden-key)
	//
	const goldenDoorWithBypassLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'door', SE: 'shortcut' } },
		{ id: 'door', name: 'Mansion Atrium', x: '1', exits: { N: 'key', E: 'trial' }, contents: ['golden-door'] },
		{ id: 'key', name: 'Basilica Annex', x: '1.5', exits: {}, contents: ['golden-key'] },
		{ id: 'shortcut', name: 'Secret Passage', x: '1', exits: { E: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should skip golden key when a bypass route exists', () => {
		const state = loadLayout(createNavState(), goldenDoorWithBypassLayout);
		// Route should use the shortcut and skip the key room
		expect(state.plannedRoute).not.toContain('key');
		expect(state.plannedRoute).toContain('shortcut');
	});

	// Regression: uber-2026-04-17 "mansion halls" topology.
	//
	// Real-world zig-zag lab where the entry room to the door has a HIGHER
	// x-coordinate than the door room itself, because the lab path loops
	// north then comes back south. Under the old x-coordinate heuristic this
	// caused the entry edge to be mis-locked and the key room to be skipped
	// from the route, leaving the golden door impassable.
	//
	//         r2 (x=175, north)
	//        ╱    ╲
	//       ╱      ╲ SE
	//      ╱ NE     ╲
	//   r1(x=38) ─ r3[door, x=140] ─NE─ trial(x=244)
	//                │ C
	//                │
	//              r4[key, x=72]   (dead-end branch)
	//
	// Rule being enforced: when a golden door blocks the section and no
	// bypass exists, the golden-key room MUST appear in the planned route.
	const zigzagGoldenDoorLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '38', exits: { NE: 'r2' } },
		{ id: 'r2', name: 'Basilica Passage', x: '175', exits: { SE: 'r3' } },
		{
			id: 'r3',
			name: 'Mansion Halls',
			x: '140',
			exits: { C: 'r4', NE: 'trial' },
			contents: ['golden-door'],
		},
		{ id: 'r4', name: 'Sepulchre Annex', x: '72', exits: { C: 'r3' }, contents: ['golden-key'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '244', exits: {} },
	]);

	// The key room's only edge is a secret passage OUT of it, so nothing can
	// enter it and the golden door can never be opened. There is no legal route.
	//
	// The one answer that must never be produced is a route through the locked
	// door: the planner would be sending the player somewhere they cannot go,
	// while `lockedDoors` still records the door as shut.
	const unreachableKeyLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'door' } },
		{ id: 'door', name: 'Mansion Atrium', x: '1', exits: { E: 'trial' }, contents: ['golden-door'] },
		{ id: 'key', name: 'Basilica Annex', x: '0.5', exits: { C: 'door' }, contents: ['golden-key'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should refuse to route through a locked door when the key is unreachable', () => {
		const state = loadLayout(createNavState(), unreachableKeyLayout);
		expect(state.lockedDoors).toEqual([['door', 'trial']]);
		expect(state.plannedRoute).toEqual([]);
	});

	// A golden door with no golden key anywhere in the section — malformed data.
	// Fails closed for the same reason: crossing it is not an option we may offer.
	const missingKeyLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'door' } },
		{ id: 'door', name: 'Mansion Atrium', x: '1', exits: { E: 'trial' }, contents: ['golden-door'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should refuse to route through a locked door when the section has no key', () => {
		const state = loadLayout(createNavState(), missingKeyLayout);
		expect(state.plannedRoute).toEqual([]);
	});

	// A darkshrine target sits BEHIND the golden door, and a bypass to the trial
	// exists. The bypass is shorter, but taking it abandons the target — and the
	// key that would have opened the way to it. Wanting the vault means the door
	// route wins despite the bypass.
	//
	//   s ─── door[golden-door] ─── vault[darkshrine]
	//   ├── key[golden-key]
	//   └── byp ─── trial
	const targetBehindDoorLayout = makeLayout([
		{ id: 's', name: 'Estate Path', x: '0', exits: { E: 'door', NE: 'key', SE: 'byp' } },
		{ id: 'key', name: 'Sepulchre Path', x: '0.5', exits: {}, contents: ['golden-key'] },
		{ id: 'door', name: 'Estate Path', x: '1', exits: { E: 'vault' }, contents: ['golden-door'] },
		{ id: 'vault', name: 'Sepulchre Path', x: '2', exits: {}, contents: ['darkshrine'] },
		{ id: 'byp', name: 'Sepulchre Path', x: '1', exits: { NE: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '3', exits: {} },
	]);

	it('should not take a bypass that abandons a target behind the golden door', () => {
		let state = loadLayout(createNavState(), targetBehindDoorLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toContain('vault');
		expect(state.plannedRoute).toContain('key');
	});

	// `pocket` is a darkshrine you can walk into but never walk out of toward the
	// trial. It must be dropped ALONE — the reachable darkshrine `far` stays on
	// the route rather than being discarded along with it.
	const unsequenceableTargetLayout = makeLayout([
		{ id: 's', name: 'Estate Path', x: '0', exits: { E: 'd', SE: 'far', C: 'pocket' } },
		{ id: 'd', name: 'Sepulchre Path', x: '1', exits: { E: 'trial' } },
		{ id: 'far', name: 'Domain Atrium', x: '1', exits: { NE: 'trial' }, contents: ['darkshrine'] },
		{ id: 'pocket', name: 'Sepulchre Path', x: '0.5', exits: {}, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should drop only the unusable target, keeping the reachable ones', () => {
		let state = loadLayout(createNavState(), unsequenceableTargetLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toContain('far');
		expect(state.plannedRoute).not.toContain('pocket');
	});

	// Walking through a golden door consumes the key and unlocks that door. The
	// pair crossed is (room we just left, room we entered) — tracked from
	// currentRoom, not previousRoom, which is already a room further back.
	it('should unlock the door the player actually walked through', () => {
		const state = processEvents(goldenDoorToTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
			{ type: 'RoomChanged', name: 'Basilica Annex' },   // key — pick it up
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
			{ type: 'RoomChanged', name: "Aspirant's Trial" }, // cross the door
		]);
		expect(state.currentRoom).toBe('trial');
		expect(state.lockedDoors).toEqual([]);
		expect(state.goldenKeys).toBe(0);
	});

	// Re-planning happens after every room, so the plan the player sees while
	// standing in the door room is computed with the key already in their pack.
	// The key-fetching phases must not run again — the pocket is empty now.
	it('should route onward from the door room once the key is in hand', () => {
		const state = processEvents(goldenDoorToTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
			{ type: 'RoomChanged', name: 'Basilica Annex' },   // key — pick it up
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
		]);
		expect(state.goldenKeys).toBe(1);
		expect(state.plannedRoute).toEqual(['door', 'trial']);
	});

	// The same door room, before the key is picked up: the fetch must still be
	// planned. Guards the boundary the rule above turns on.
	it('should still plan the key fetch from the door room while the key is unheld', () => {
		const state = processEvents(goldenDoorToTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
		]);
		expect(state.goldenKeys).toBe(0);
		expect(state.plannedRoute).toEqual(['door', 'key', 'door', 'trial']);
	});

	// A door room with two forward exits produces two locked pairs against one
	// key — poelab never says which exit is the door, so both are locked. One
	// key opens the one door, so walking either pair opens both: the player who
	// steps out to `side` and comes back must not be sent for the key again.
	//
	//   r1 ─── door[golden-door] ─┬─ trial
	//            │                └─ side
	//          key[golden-key]
	const twoLockedExitsLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'door' } },
		{
			id: 'door',
			name: 'Mansion Atrium',
			x: '1',
			exits: { N: 'key', NE: 'side', E: 'trial' },
			contents: ['golden-door'],
		},
		{ id: 'key', name: 'Basilica Annex', x: '1.5', exits: {}, contents: ['golden-key'] },
		{ id: 'side', name: 'Sepulchre Path', x: '2', exits: {} },
		{ id: 'trial', name: "Aspirant's Trial", x: '3', exits: {} },
	]);

	// The premise the test below rests on: poelab never says which exit is the
	// door, so BOTH forward exits of the door room lock. Asserted here rather
	// than assumed — narrow this to one pair per door room and the sibling-exit
	// test would keep passing while its scenario quietly stopped existing.
	it('should lock both forward exits of a door room that has two', () => {
		const state = loadLayout(createNavState(), twoLockedExitsLayout);
		expect(state.lockedDoors).toEqual([
			['door', 'side'],
			['door', 'trial'],
		]);
	});

	it('should leave the door open after the key is spent on a sibling exit', () => {
		const state = processEvents(twoLockedExitsLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
			{ type: 'RoomChanged', name: 'Basilica Annex' },   // key — pick it up
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
			{ type: 'RoomChanged', name: 'Sepulchre Path' },   // cross the door to side
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door again
		]);
		expect(state.lockedDoors).toEqual([]);
		expect(state.goldenKeys).toBe(0);
		expect(state.plannedRoute).toEqual(['door', 'trial']);
	});

	it('keep:critical keeps the golden door open on reload so the route does not send the player for a spent key', () => {
		const atDoor = processEvents(twoLockedExitsLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },
			{ type: 'RoomChanged', name: 'Mansion Atrium' },
			{ type: 'RoomChanged', name: 'Basilica Annex' },
			{ type: 'RoomChanged', name: 'Mansion Atrium' },
			{ type: 'RoomChanged', name: 'Sepulchre Path' },
			{ type: 'RoomChanged', name: 'Mansion Atrium' },
		]);
		expect(atDoor.plannedRoute, 'arrange: expected an open route through the door').toEqual(['door', 'trial']);

		const reloaded = loadLayout(atDoor, { ...twoLockedExitsLayout });
		expect(reloaded.plannedRoute).toEqual(['door', 'trial']);
	});

	// Only ONE of a door room's exits is really the door, so walking one of them
	// without a key proves that exit was not it. The crossing narrows the
	// candidate set; it must not empty it. Clearing all of them here sent
	// 2026-04-05 Uber through the real door with no key.
	it('should keep the sibling exits locked when one is crossed without a key', () => {
		const state = processEvents(twoLockedExitsLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
			{ type: 'RoomChanged', name: 'Sepulchre Path' },   // side — no key held
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
		]);
		expect(state.goldenKeys).toBe(0);
		expect(state.lockedDoors).toEqual([['door', 'trial']]);
		expect(state.plannedRoute).toEqual(['door', 'key', 'door', 'trial']);
	});

	// A lab tool runs the same daily layout over and over, and each run consumes
	// the locks it walks through. Run 2 must start with the door shut again.
	it('should re-arm the doors when a new run enters the plaza', () => {
		const finished = processEvents(goldenDoorToTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },
			{ type: 'RoomChanged', name: 'Mansion Atrium' },
			{ type: 'RoomChanged', name: 'Basilica Annex' },
			{ type: 'RoomChanged', name: 'Mansion Atrium' },
			{ type: 'RoomChanged', name: "Aspirant's Trial" },  // door spent
		]);
		expect(finished.lockedDoors).toEqual([]);

		const nextRun = handleNavEvent(
			handleNavEvent(finished, { type: 'LabExited' }),
			{ type: 'PlazaEntered' },
		);
		expect(nextRun.lockedDoors).toEqual([['door', 'trial']]);
		expect(nextRun.plannedRoute).toEqual(['r1', 'door', 'key', 'door', 'trial']);
	});

	// The counter is a key count, not a visit count: the pocket is empty the
	// second time. An inflated count survives the spend at the door and leaves
	// routing believing a door it never opened is open.
	it('should count at most one golden key when the pocket is re-entered', () => {
		const state = processEvents(goldenDoorToTrialLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },  // r1
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // door
			{ type: 'RoomChanged', name: 'Basilica Annex' },   // key
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
			{ type: 'RoomChanged', name: 'Basilica Annex' },   // key pocket again
			{ type: 'RoomChanged', name: 'Mansion Atrium' },   // back to door
			{ type: 'RoomChanged', name: "Aspirant's Trial" }, // spend it
		]);
		expect(state.goldenKeys).toBe(0);
	});

	// Holding the key opens the door; it does not excuse the router from the
	// targets sitting behind it. `vault` is a detour off the door room, so a
	// re-plan that degraded to a plain cheapest path once the key was in hand
	// would walk straight past it to the trial.
	//
	//   s ─── door[golden-door] ─┬─ trial
	//   └── key[golden-key]      └─ vault[darkshrine]
	const targetBehindOpenedDoorLayout = makeLayout([
		{ id: 's', name: 'Estate Path', x: '0', exits: { E: 'door', NE: 'key' } },
		{ id: 'key', name: 'Sepulchre Annex', x: '0.5', exits: {}, contents: ['golden-key'] },
		{
			id: 'door',
			name: 'Mansion Atrium',
			x: '1',
			exits: { N: 'vault', E: 'trial' },
			contents: ['golden-door'],
		},
		{ id: 'vault', name: 'Basilica Halls', x: '1.5', exits: {}, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should still collect a target behind the door once the key is in hand', () => {
		let state = loadLayout(createNavState(), targetBehindOpenedDoorLayout);
		state = setStrategy(state, 'darkshrines');
		for (const name of ['Estate Path', 'Sepulchre Annex', 'Estate Path']) {
			state = handleNavEvent(state, { type: 'RoomChanged', name });
		}
		expect(state.currentRoom).toBe('s');
		expect(state.plannedRoute).toEqual(['s', 'door', 'vault', 'door', 'trial']);
	});

	// The golden KEY and golden DOOR can occupy the SAME room. Rare, but real:
	// it occurs twice in the vendored poelab layouts (2018-01-09_merciless room
	// 6, and 2018-01-10_merciless room 1, which is also the lab entrance).
	// No backtrack waypoint is needed — you pick the key up standing in the
	// doorway. That falls out of the structure, not a special case: phase 2
	// already starts at this room, so naming it a waypoint is the identity.
	const sameRoomKeyAndDoorLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'kd' } },
		{
			id: 'kd',
			name: 'Mansion Atrium',
			x: '1',
			exits: { E: 'trial' },
			contents: ['golden-key', 'golden-door'],
		},
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should route straight through a room holding both the key and the door', () => {
		const state = loadLayout(createNavState(), sameRoomKeyAndDoorLayout);
		expect(state.plannedRoute).toEqual(['r1', 'kd', 'trial']);
	});

	// Same, but the entrance itself holds both — the 2018-01-10_merciless shape.
	const entranceKeyAndDoorLayout = makeLayout([
		{
			id: 'kd',
			name: 'Mansion Atrium',
			x: '0',
			exits: { E: 'mid' },
			contents: ['golden-key', 'golden-door'],
		},
		{ id: 'mid', name: 'Estate Path', x: '1', exits: { E: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should route from an entrance that holds both the key and the door', () => {
		const state = loadLayout(createNavState(), entranceKeyAndDoorLayout);
		expect(state.plannedRoute).toEqual(['kd', 'mid', 'trial']);
	});

	it('should route through key room on zig-zag layouts where entry x > door x', () => {
		const state = loadLayout(createNavState(), zigzagGoldenDoorLayout);
		// Rule: key room MUST be visited when the door blocks the trial.
		expect(state.plannedRoute).toContain('r4');
		// Player must backtrack through the door room after grabbing the key.
		const keyIdx = state.plannedRoute.indexOf('r4');
		const trialIdx = state.plannedRoute.indexOf('trial');
		expect(keyIdx).toBeLessThan(trialIdx);
		// And trial is still reached at the end.
		expect(state.plannedRoute[state.plannedRoute.length - 1]).toBe('trial');
	});
});

describe('Route strategy', () => {
	const simpleLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'r2', SE: 'r3' } },
		{ id: 'r2', name: 'Domain Crossing', x: '1', exits: { W: 'r1', E: 'trial' }, contents: ['darkshrine'] },
		{ id: 'r3', name: 'Basilica Halls', x: '1', exits: { NW: 'r1', E: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: { W: 'r2', W2: 'r3' } },
	]);

	// Regression: "Shortest" strategy visibly detoured through content rooms.
	//
	// r1 has a direct edge to the trial (cost 5), plus a branch through a
	// darkshrine room (cost 27). The darkshrine tiebreaker may only choose
	// between routes of EQUAL cost — this branch is strictly more expensive, so
	// it must be discarded before content is even considered.
	//
	//   r1 ─────────────── trial
	//    └── r2[darkshrine] ──┘
	const darkshrineDetourLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'trial', SE: 'r2' } },
		{ id: 'r2', name: 'Domain Crossing', x: '1', exits: { NE: 'trial' }, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should take the direct edge under shortest even when a darkshrine detour exists', () => {
		const state = loadLayout(createNavState(), darkshrineDetourLayout);
		expect(state.plannedRoute).toEqual(['r1', 'trial']);
	});

	it('should still visit the darkshrine under the darkshrines strategy', () => {
		let state = loadLayout(createNavState(), darkshrineDetourLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toEqual(['r1', 'r2', 'trial']);
	});

	it('keep:critical omits a visited shrine on reload so the route does not send the player back to it', () => {
		const pastShrine = processEvents(darkshrineDetourLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },
			{ type: 'RoomChanged', name: 'Domain Crossing' },
			{ type: 'RoomChanged', name: 'Estate Walkways' },
		], 'darkshrines');
		expect(pastShrine.plannedRoute, 'arrange: expected to have finished the shrine detour').toEqual(['r1', 'trial']);

		const reloaded = loadLayout(pastShrine, { ...darkshrineDetourLayout });
		expect(reloaded.plannedRoute).toEqual(['r1', 'trial']);
	});

	// Two branches of EQUAL cost (Estate Path and Estate Passage both cost 11),
	// only one holding a darkshrine. The non-darkshrine branch is listed first in
	// `exits` so the search reaches it first — picking the first arrival would
	// yield r3, so this fails if the tiebreaker is removed rather than reordered.
	//
	//   r1 ─── r3 ─────────── trial
	//    └── r2[darkshrine] ────┘
	const equalCostTieLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'r3', SE: 'r2' } },
		{ id: 'r3', name: 'Estate Path', x: '1', exits: { E: 'trial' } },
		{ id: 'r2', name: 'Estate Passage', x: '1', exits: { NE: 'trial' }, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should prefer the darkshrine branch when both branches cost the same', () => {
		let state = loadLayout(createNavState(), equalCostTieLayout);
		state = setStrategy(state, 'darkshrines-on-route');
		expect(state.plannedRoute).toEqual(['r1', 'r2', 'trial']);
	});

	// Room traversal cost, not hop count, decides the route (LabCompass parity).
	//
	//   r1 ─── big[Domain Atrium, 22] ──────────── trial     2 hops, cost 27
	//    └──── s1[Sepulchre Path, 9] ─ s2[9] ───── trial     3 hops, cost 23
	const weightedCostLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'big', SE: 's1' } },
		{ id: 'big', name: 'Domain Atrium', x: '1', exits: { E: 'trial' } },
		{ id: 's1', name: 'Sepulchre Path', x: '1', exits: { E: 's2' } },
		{ id: 's2', name: 'Sepulchre Path', x: '2', exits: { NE: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '3', exits: {} },
	]);

	it('should take more small rooms over fewer expensive ones', () => {
		const state = loadLayout(createNavState(), weightedCostLayout);
		expect(state.plannedRoute).toEqual(['r1', 's1', 's2', 'trial']);
	});

	// A room name absent from the cost tables must not be treated as free —
	// a zero-cost unknown would attract every route through it.
	//
	//   r1 ─── mystery[unknown name] ───── trial
	//    └──── cheap[Sepulchre Path, 9] ────┘
	const unknownRoomNameLayout = makeLayout([
		{ id: 'r1', name: 'Estate Walkways', x: '0', exits: { E: 'mystery', SE: 'cheap' } },
		{ id: 'mystery', name: 'Voidborn Terrace', x: '1', exits: { E: 'trial' } },
		{ id: 'cheap', name: 'Sepulchre Path', x: '1', exits: { NE: 'trial' } },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should not route through an unknown room name as if it were free', () => {
		const state = loadLayout(createNavState(), unknownRoomNameLayout);
		expect(state.plannedRoute).toEqual(['r1', 'cheap', 'trial']);
	});

	// Secret passages ('C' exits) are one-way — openable from one side only.
	// `shrine`'s ONLY connection is a secret passage OUT of it into r2, so the
	// player can never enter it. Treating that edge as bidirectional would make
	// the router send them r1 → r2 → shrine → r2 → trial, through a door that
	// does not open from r2's side.
	const oneWaySecretPassageLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'r2' } },
		{ id: 'r2', name: 'Estate Path', x: '1', exits: { E: 'trial' } },
		{ id: 'shrine', name: 'Sepulchre Path', x: '1.5', exits: { C: 'r2' }, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should not enter a room reachable only backwards through a secret passage', () => {
		let state = loadLayout(createNavState(), oneWaySecretPassageLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toEqual(['r1', 'r2', 'trial']);
	});

	// Once Izaro is beaten you cannot walk back into the trial room. All three
	// Izaro rooms share the name "Aspirant's Trial", so RoomChanged for that name
	// is resolved by adjacency to where the player stands — and if the beaten
	// trial behind them counts as adjacent, there are two candidates.
	//
	// This layout defeats both fallbacks that would otherwise rescue it: the
	// player walks straight into trial2 while the planned route points at the
	// darkshrine first (so the on-route shortcut does not apply), and trial2 sits
	// at a LOWER x than r2 (zig-zag), so "prefer forward" finds no single
	// candidate either. With a bidirectional trial gate the position is dropped.
	//
	//   r1 → trial1 → r2 ─── trial2 (x=1.5, behind r2)
	//                  └── shrine[darkshrine] ──┘
	const zigzagTrialGateLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'trial1' } },
		{ id: 'trial1', name: "Aspirant's Trial", x: '1', exits: { E: 'r2' } },
		{ id: 'r2', name: 'Estate Path', x: '2', exits: { NE: 'shrine', E: 'trial2' } },
		{ id: 'shrine', name: 'Sepulchre Path', x: '2.5', exits: { SE: 'trial2' }, contents: ['darkshrine'] },
		{ id: 'trial2', name: "Aspirant's Trial", x: '1.5', exits: {} },
	]);

	it('should resolve the trial ahead rather than the beaten one behind', () => {
		const state = processEvents(zigzagTrialGateLayout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Path' },        // → r1
			{ type: 'RoomChanged', name: "Aspirant's Trial" },   // → trial1
			{ type: 'RoomChanged', name: 'Estate Path' },        // → r2
			{ type: 'RoomChanged', name: "Aspirant's Trial" },   // → trial2, not trial1
		], 'darkshrines');
		expect(state.currentRoom).toBe('trial2');
	});

	// Two darkshrine targets, so the router compares whole candidate ROUTES (one
	// per target ordering) rather than single paths. Visiting b then a forces a
	// re-crossing of b, which scores HIGHER (b counted twice) while costing more.
	// Cost must win: this is what pins the minimum-cost filter in the tiebreaker
	// chokepoint, the one place a pricier-but-shrine-richer route could sneak in.
	//
	//   r1 → a[darkshrine] → b[darkshrine] → trial
	const twoTargetOrderingLayout = makeLayout([
		{ id: 'r1', name: 'Estate Path', x: '0', exits: { E: 'a', SE: 'b' } },
		{ id: 'a', name: 'Sepulchre Path', x: '1', exits: { E: 'b' }, contents: ['darkshrine'] },
		{ id: 'b', name: 'Sepulchre Path', x: '2', exits: { E: 'trial' }, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '3', exits: {} },
	]);

	it('should not pick a pricier route just because it re-crosses a darkshrine', () => {
		let state = loadLayout(createNavState(), twoTargetOrderingLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toEqual(['r1', 'a', 'b', 'trial']);
	});

	it('should route to the new layout targets when a layout is loaded', () => {
		// Reproduces importing a poelab file while a content strategy is active:
		// loadLayout must route against THIS layout's targets, not the last one's.
		// The two layouts name their darkshrines differently on purpose — with
		// matching ids the stale targets coincide and the bug hides.
		let state = loadLayout(createNavState(), twoTargetOrderingLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.targetRooms).toEqual(['a', 'b']);

		state = loadLayout(state, darkshrineDetourLayout);
		expect(state.plannedRoute).toEqual(['r1', 'r2', 'trial']);
	});

	// A truncated or hand-edited export can point an exit at an id that is not in
	// `rooms`. Section detection must skip it rather than compute rooms[NaN].
	const danglingExitLayout = makeLayout([
		{ id: 'a', name: 'Estate Path', x: '0', exits: { E: 't1' } },
		{ id: 't1', name: "Aspirant's Trial", x: '1', exits: { NE: 'ghost', N: 'b' } },
		{ id: 'b', name: 'Estate Path', x: '2', exits: { E: 't2' } },
		{ id: 't2', name: "Aspirant's Trial", x: '3', exits: {} },
	]);

	it('should ignore a trial exit pointing at a room that does not exist', () => {
		const state = loadLayout(createNavState(), danglingExitLayout);
		expect(state.plannedRoute).toEqual(['a', 't1', 'b', 't2']);
	});

	// A trial exit pointing BACK up the array cannot open a section — sections are
	// contiguous windows, so honouring it would carve a non-contiguous one and
	// swallow the following section.
	const backwardTrialExitLayout = makeLayout([
		{ id: 'a', name: 'Estate Path', x: '0', exits: { E: 't1' } },
		{ id: 't1', name: "Aspirant's Trial", x: '1', exits: { E: 'b' } },
		{ id: 'b', name: 'Estate Path', x: '2', exits: { E: 't2' } },
		{ id: 't2', name: "Aspirant's Trial", x: '3', exits: { W: 'b', NE: 'c' } },
		{ id: 'c', name: 'Estate Path', x: '4', exits: { E: 't3' } },
		{ id: 't3', name: "Aspirant's Trial", x: '5', exits: {} },
	]);

	it('should not open a section on a trial exit pointing backwards', () => {
		const state = loadLayout(createNavState(), backwardTrialExitLayout);
		expect(state.plannedRoute.at(-1)).toBe('t3');
	});

	// A trial with two forward exits has two doors into ONE section, not two
	// sections. Taking the later one misfiles the earlier room into the section
	// already beaten, where the trial sink puts it out of reach.
	const twoForwardExitsLayout = makeLayout([
		{ id: 'a', name: 'Estate Path', x: '0', exits: { E: 't1' } },
		{ id: 't1', name: "Aspirant's Trial", x: '1', exits: { NE: 'b', N: 'c' } },
		{ id: 'b', name: 'Estate Path', x: '2', exits: { E: 'c' }, contents: ['darkshrine'] },
		{ id: 'c', name: 'Estate Path', x: '3', exits: { E: 't2' } },
		{ id: 't2', name: "Aspirant's Trial", x: '4', exits: {} },
	]);

	it('should open one section from the earliest of two forward trial exits', () => {
		let state = loadLayout(createNavState(), twoForwardExitsLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toEqual(['a', 't1', 'b', 'c', 't2']);
	});

	// Rooms listed after the final trial belong to the last section. If they are
	// not absorbed they land in no section, so they can never become targets.
	// `tail` is listed after the final trial AND that trial has a forward exit to
	// it, so it opens a window of its own — one containing no trial. Absorbing it
	// into the previous section is what keeps it eligible as a target; otherwise
	// it belongs to no section and can never be routed to. It is also reachable
	// from `b`, as real tail rooms are — reachable only through the trial would
	// make it unreachable anyway, since the trial is a sink.
	const tailAfterFinalTrialLayout = makeLayout([
		{ id: 'a', name: 'Estate Path', x: '0', exits: { E: 't1' } },
		{ id: 't1', name: "Aspirant's Trial", x: '1', exits: { E: 'b' } },
		{ id: 'b', name: 'Estate Path', x: '2', exits: { E: 't2', NE: 'tail' } },
		{ id: 't2', name: "Aspirant's Trial", x: '3', exits: { NE: 'tail' } },
		{ id: 'tail', name: 'Sepulchre Path', x: '2.5', exits: {}, contents: ['darkshrine'] },
	]);

	it('should still target a darkshrine listed after the final trial', () => {
		let state = loadLayout(createNavState(), tailAfterFinalTrialLayout);
		state = setStrategy(state, 'darkshrines');
		expect(state.plannedRoute).toContain('tail');
		expect(state.plannedRoute.at(-1)).toBe('t2');
	});

	// Closes a gap I had written off as unconstructible: two candidate ROUTES of
	// equal cost but different darkshrine count, which is what the tiebreaker in
	// pickCheapestPreferringDarkshrines exists to decide. One-way secret passages
	// make it possible — the p→q leg and the q→p leg are different rooms, so the
	// ring is cost-symmetric but shrine-asymmetric.
	//
	// Targets are set manually: under the darkshrines strategy `x` would itself
	// become a target and collapse the case. permutations() yields ['p','q']
	// first, so the shrine-free route is the one a naive "take the first
	// cheapest" would return.
	const asymmetricRingLayout = makeLayout([
		{ id: 's', name: 'Estate Walkways', x: '0', exits: { E: 'p', SE: 'q' } },
		{ id: 'p', name: 'Sepulchre Path', x: '1', exits: { C: 'y', NE: 'trial' } },
		{ id: 'q', name: 'Sepulchre Path', x: '1', exits: { C: 'x', NE: 'trial' } },
		{ id: 'y', name: 'Sepulchre Path', x: '1.5', exits: { C: 'q' } },
		{ id: 'x', name: 'Sepulchre Path', x: '1.5', exits: { C: 'p' }, contents: ['darkshrine'] },
		{ id: 'trial', name: "Aspirant's Trial", x: '2', exits: {} },
	]);

	it('should prefer the target order whose connecting leg passes a darkshrine', () => {
		let state = loadLayout(createNavState(), asymmetricRingLayout);
		state = setStrategy(state, 'darkshrines-on-route');
		state = toggleTargetRoom(state, 'p');
		state = toggleTargetRoom(state, 'q');
		// p→y→q and q→x→p both cost 32; only the second passes the shrine.
		expect(state.plannedRoute).toEqual(['s', 'q', 'x', 'p', 'trial']);
	});

	// The two cheapest-route strategies differ ONLY here: a tie. Both branches
	// cost 11, one holds a darkshrine. 'shortest' means shortest with nothing
	// else steering it; 'darkshrines-on-route' takes the shrine when it is free.
	// Neither may ever lengthen the route to reach one — that is what the
	// 'darkshrines' strategy is for.
	it('should ignore a free darkshrine under shortest', () => {
		let state = loadLayout(createNavState(), equalCostTieLayout);
		state = setStrategy(state, 'shortest');
		expect(state.plannedRoute).toEqual(['r1', 'r3', 'trial']);
	});

	it('should take a free darkshrine under darkshrines-on-route', () => {
		let state = loadLayout(createNavState(), equalCostTieLayout);
		state = setStrategy(state, 'darkshrines-on-route');
		expect(state.plannedRoute).toEqual(['r1', 'r2', 'trial']);
	});

	it('should not detour for a darkshrine under darkshrines-on-route', () => {
		let state = loadLayout(createNavState(), darkshrineDetourLayout);
		state = setStrategy(state, 'darkshrines-on-route');
		// The shrine branch costs 27 against 5 direct — free means free.
		expect(state.plannedRoute).toEqual(['r1', 'trial']);
	});

	it('should default to taking free darkshrines', () => {
		expect(createNavState().strategy).toBe('darkshrines-on-route');
	});

	it('should preserve strategy when reloading layout', () => {
		let state = loadLayout(createNavState(), simpleLayout);
		state = setStrategy(state, 'darkshrines');
		// Reload layout — strategy must survive
		state = loadLayout(state, simpleLayout);
		expect(state.strategy).toBe('darkshrines');
	});
});

describe('roomCost', () => {
	it.each([
		['Estate Path', 11],
		['Domain Atrium', 22],
		['Sepulchre Path', 9],
		["Aspirant's Trial", 5],
		['Voidborn Terrace', 16],  // neither affix known
		['Sepulchre', 16],         // one word — no suffix to price
		// poelab ships lowercase, Client.txt title-cases — both must price alike.
		['estate path', 11],
		['ESTATE PATH', 11],
		['Domain atrium', 22],
	])('should charge %s as %i', (name, expected) => {
		expect(roomCost({ name: name as string, contents: [] })).toBe(expected);
	});

	// The point of the unknown-room fallback is that it must never look like a
	// bargain. Pinning the exact constant alone would let 10 (cheaper than the
	// cheapest real room) pass; this states the property the fallback exists for.
	it('should charge an unknown room more than the cheapest known room', () => {
		expect(roomCost({ name: 'Voidborn Terrace', contents: [] }))
			.toBeGreaterThan(roomCost({ name: 'Sepulchre Path', contents: [] }));
	});

	it('should charge a missing room the unknown-room cost rather than nothing', () => {
		expect(roomCost(undefined)).toBe(16);
	});
});

describe('routeCost', () => {
	const rooms = new Map([
		['start', { name: 'Domain Atrium', contents: [] }],   // 22 — must NOT be charged
		['next', { name: 'Sepulchre Path', contents: [] }],   // 9
		['trial', { name: "Aspirant's Trial", contents: [] }], // 5
	]);

	it('should charge every room entered', () => {
		expect(routeCost(['start', 'next', 'trial'], rooms)).toBe(14);
	});

	it('should not charge the room the player already stands in', () => {
		expect(routeCost(['start'], rooms)).toBe(0);
	});
});

// Real poelab exports, vendored from LabCompass's test data (GPL-3.0). The
// planner feeds imported poelab JSON to loadLayout verbatim, so these are the
// only fixtures that exercise the shape production actually sees — including
// lowercase room names, which a hand-written TitleCase fixture cannot catch.
describe('real poelab layouts', () => {
	const STRATEGIES: RouteStrategy[] = [
		'shortest',
		'darkshrines-on-route',
		'darkshrines',
		'darkshrines-argus',
		'everything',
	];

	const layouts = import.meta.glob('./__fixtures__/poelab-*.json', {
		eager: true,
		import: 'default',
	}) as Record<string, LabLayout>;

	it('should load at least one vendored layout', () => {
		expect(Object.keys(layouts).length).toBeGreaterThan(0);
	});

	for (const [path, layout] of Object.entries(layouts)) {
		const name = path.split('/').pop();

		it(`should price every room in ${name} from the cost tables`, () => {
			// An unrecognised name falls back to UNKNOWN_ROOM_COST, which flattens
			// the cost model toward hop counting. Real layouts must never do that.
			// Asked via isRoomNamePriced, not `=== 16`: "sanitorium halls" really
			// does cost 16, so the number cannot distinguish the two.
			const unpriced = layout.rooms
				.filter((room) => !isRoomNamePriced(room.name))
				.map((room) => room.name);
			expect(unpriced).toEqual([]);
		});

		// A beaten Izaro cannot be re-entered. A route naming the same trial twice
		// is unwalkable — it was the visible symptom of sections being cut on
		// array order instead of on the trials' own exits.
		it(`should never re-enter a beaten trial in ${name}`, () => {
			const trialIds = new Set(
				layout.rooms.filter((r) => r.name.toLowerCase() === "aspirant's trial").map((r) => r.id),
			);
			for (const strategy of STRATEGIES) {
				let state = loadLayout(createNavState(), layout);
				state = setStrategy(state, strategy);
				const revisited = state.plannedRoute.filter(
					(id, i) => trialIds.has(id) && state.plannedRoute.indexOf(id) !== i,
				);
				expect(revisited, `${strategy}: ${state.plannedRoute.join('>')}`).toEqual([]);
			}
		});

		// Walk the route the way the player would and check the door rule holds:
		// a locked pair is only crossed after the key has been picked up.
		//
		// Not "one key per locked edge": poelab leaves content_directions empty,
		// so we cannot tell WHICH exit of a golden-door room is the door and lock
		// every forward exit of it. A room holding both the key and the door with
		// two onward exits — which real data does contain, see the 2026-04-06
		// fixture — then shows two locked pairs against one key, legitimately.
		it(`should never cross a golden door without a key in ${name}`, () => {
			for (const strategy of STRATEGIES) {
				let state = loadLayout(createNavState(), layout);
				state = setStrategy(state, strategy);

				const locked = state.lockedDoors.map(([a, b]) => `${a}|${b}`);
				let hasKey = false;
				const crossings: string[] = [];

				state.plannedRoute.forEach((id, i) => {
					const room = state.roomById.get(id);
					if (room?.contents.some((c) => c.toLowerCase().includes('golden-key'))) hasKey = true;
					if (i === 0) return;
					const pair = [state.plannedRoute[i - 1], id].sort().join('|');
					if (locked.includes(pair) && !hasKey) crossings.push(pair);
				});

				expect(crossings, `${strategy}: ${state.plannedRoute.join('>')}`).toEqual([]);
			}
		});

		it.each(STRATEGIES)(`should reach the final trial in ${name} (%s)`, (strategy) => {
			let state = loadLayout(createNavState(), layout);
			state = setStrategy(state, strategy);
			const lastTrial = [...layout.rooms]
				.reverse()
				.find((r) => r.name.toLowerCase() === "aspirant's trial");
			// Also the guard that keeps the two invariants above honest: they
			// assert on an empty array, so an empty route would satisfy them.
			expect(state.plannedRoute.at(-1)).toBe(lastTrial!.id);
		});

		// The invariants above check the route as PLANNED. This walks it the way
		// the player does, re-planning after every room, because that is the state
		// the overlay is actually in — and it is where re-entry survived: standing
		// IN a trial matched no section (roomIds excludes trials), so the router
		// fell back to section 0 and pointed the player back through the Izaro
		// they had just beaten.
		it(`should never plan a route back into a trial already beaten in ${name}`, () => {
			let state = loadLayout(createNavState(), layout);
			state = handleNavEvent(state, { type: 'PlazaEntered' });

			const trialIds = new Set(
				layout.rooms.filter((r) => r.name.toLowerCase() === "aspirant's trial").map((r) => r.id),
			);
			const beaten = new Set<string>();
			const walked: string[] = [];

			for (const roomId of [...state.plannedRoute]) {
				const room = state.roomById.get(roomId)!;
				state = handleNavEvent(state, { type: 'RoomChanged', name: room.name });
				walked.push(state.currentRoom ?? '?');
				if (state.currentRoom && trialIds.has(state.currentRoom)) beaten.add(state.currentRoom);

				const replanned = state.plannedRoute.filter((id) => beaten.has(id) && id !== state.currentRoom);
				expect(replanned, `at ${walked.join('>')} | route ${state.plannedRoute.join('>')}`).toEqual([]);
			}
		});

		// The overlay marks each door on the room circle at the angle of its
		// direction, so two doors sharing a direction land on the same point and
		// the second hides the first — including hiding an on-route door behind
		// an off-route one.
		it(`should give every room at most one door per direction in ${name}`, () => {
			for (const [roomId, doors] of doorsOf(layout)) {
				const dirs = doors.map(([dir]) => dir);
				expect(new Set(dirs).size, `${roomId}: ${dirs.join(',')}`).toBe(dirs.length);
			}
		});

		// A room the player can walk into has a door they can walk back out of.
		// poelab lists exits forward-only, so a dead-end branch room describes
		// none of its own and rendered no door marker at all.
		it(`should give every reachable room a door in ${name}`, () => {
			const doors = doorsOf(layout);
			const reachable = new Set(
				layout.rooms.flatMap((room) => Object.values(room.exits) as string[]),
			);
			for (const roomId of reachable) {
				expect(doors.get(roomId)?.length, `room ${roomId}`).toBeGreaterThan(0);
			}
		});

		// Doors are what the player can still use. A beaten trial cannot be
		// re-entered and a secret passage does not open from the far side, so
		// neither may earn a reverse door — the same two exceptions the adjacency
		// build makes.
		it(`should not invent a door back through a trial or secret passage in ${name}`, () => {
			const doors = doorsOf(layout);
			const roomById = new Map(layout.rooms.map((r) => [r.id, r]));

			for (const [roomId, roomDoors] of doors) {
				for (const [, targetId] of roomDoors) {
					const target = roomById.get(targetId);
					if (!target) continue;
					// Own exits are always legitimate; only added reverses are checked.
					if (Object.values(roomById.get(roomId)!.exits).includes(targetId)) continue;

					expect(
						target.name.toLowerCase() === "aspirant's trial",
						`${roomId} got a door back into trial ${targetId}`,
					).toBe(false);
					expect(
						Object.entries(target.exits).some(([d, id]) => id === roomId && d === 'C'),
						`${roomId} got a door back through secret passage from ${targetId}`,
					).toBe(false);
				}
			}
		});
	}
});

// The 2026-08-02 Uber layout is the one the 0.7.3 overlay mis-tracked: rooms 3
// and 7 are both "sepulchre annex", 7 holds the golden key, and Client.txt
// announced the name twice on entry.
describe('2026-08-02 Uber layout', () => {
	const layout = uber20260802 as unknown as LabLayout;

	it('should stay in the golden-key room when its name is announced twice', () => {
		const state = processEvents(layout, [
			{ type: 'PlazaEntered' },
			{ type: 'RoomChanged', name: 'Estate Path' },
			{ type: 'RoomChanged', name: 'Estate Crossing' },
			{ type: 'RoomChanged', name: "Aspirant's Trial" },
			{ type: 'RoomChanged', name: 'Sepulchre Atrium' },
			{ type: 'RoomChanged', name: 'Sepulchre Annex' },
			{ type: 'RoomChanged', name: 'Sepulchre Annex' },
		]);

		// Room 3 is the other "sepulchre annex" — a dead end back in section 1,
		// behind a beaten Izaro. Landing there re-planned the run from scratch.
		expect(state.currentRoom).toBe('7');
		expect(state.plannedRoute[0]).toBe('7');
	});

	it('should mark the dead-end branch rooms with the door they were entered by', () => {
		const doors = doorsOf(layout);

		// Rooms 3, 4 and 7 carry `exits: {}` in the payload. Each is an end room
		// with one preset door (NE), which its single unknown reverse takes.
		expect(doors.get('3')).toEqual([['NE', '2']]);
		expect(doors.get('4')).toEqual([['NE', '2']]);
		expect(doors.get('7')).toEqual([['NE', '6']]);
	});

	it('should mark a forward exit at the preset door it was normalized onto', () => {
		// Room 6 (c_quad_door) exits N→8 normalizes onto preset door NW.
		expect(doorsOf(layout).get('6')).toContainEqual(['NW', '8']);
	});
});

describe('getNextExitText', () => {
	const merciless2018 = merciless20180109 as unknown as LabLayout;
	const at = (layout: LabLayout, current: string, next: string, previous: string | null = null): NavState => ({
		...loadLayout(createNavState(), layout),
		currentRoom: current,
		previousRoom: previous,
		plannedRoute: [current, next],
	});

	it('gives the raw layout direction for a room whose area code matches no preset', () => {
		// 2018 Merciless room 2 ('3_labyrinth_p_branch_bottleneck_2') exits NE to 3.
		expect(getNextDirection(at(merciless2018, '2', '3'))).toBe('NE');
	});

	it('names a known exit direction and the room it leads to', () => {
		// 2018 Merciless room 2 exits NE to 3; its area code matches no preset.
		expect(getNextExitText(at(merciless2018, '2', '3'))).toBe('Northeast Exit — mansion passage');
	});

	it('says Back to Previous Room when the next room is the one the player came from', () => {
		// Room 1 reaches 2 by NE; 2 has no exit back, so its direction to 1 is unknown.
		expect(getNextExitText(at(merciless2018, '2', '1', '1'))).toBe('Back to Previous Room');
	});

	it('says Unmarked Exit for an unknown direction into a room the player did not come from', () => {
		expect(getNextExitText(at(merciless2018, '2', '1'))).toBe('Unmarked Exit — estate path');
	});

	it('says Secret Passage when a secret passage is the only connection', () => {
		const layout = makeLayout([
			{ id: 'a', name: 'Nowhere A', x: '0', exits: { C: 'b' } },
			{ id: 'b', name: 'Nowhere B', x: '1', exits: {} },
		]);
		expect(getNextExitText(at(layout, 'a', 'b'))).toBe('Secret Passage — Nowhere B');
	});

	it('says Opposite Exit when a trial leads back into its own section by an unknown door', () => {
		// Trial 7 closes the section holding room 8, which exits NE into it.
		expect(getNextExitText(at(merciless2018, '7', '8'))).toBe('Opposite Exit — basilica passage');
	});
});

describe('deriveRoomDoors reverse markers', () => {
	it('gives no door back through the trial that opened the section into an exitless room', () => {
		const layout = makeLayout([
			{ id: 'a', name: 'Estate Path', x: '0', exits: { E: 't' } },
			{ id: 't', name: "Aspirant's Trial", x: '1', exits: { E: 'x' } },
			{ id: 'x', name: 'Nowhere X', x: '2', exits: {} },
		]);
		expect(doorsOf(layout).get('x')).toEqual([]);
	});
});

describe('resolveRouteDoors', () => {
	// 2026-07-28 Uber, planned route 1>3>4>3>5>6>8>10>11>14>16; trials 5, 10, 16.
	const july28 = uber20260728 as unknown as LabLayout;
	const route = ['1', '3', '4', '3', '5', '6', '8', '10', '11', '14', '16'];
	const doorsOf = (roomId: string, plannedRoute: string[], previous: string | null, areaCode: string | null) =>
		resolveRouteDoors(july28.rooms, plannedRoute, roomId, previous, areaCode ? getPresetByAreaCode(areaCode) : null);

	it('gives entry and exit doors of a room mid-route', () => {
		// c_branch_bottleneck_1 (S, NW, N): own exits NE>10 to N, NW>9 to NW; the
		// unknown reverse from 6 takes the door left over, S.
		expect(doorsOf('8', route, null, 'c_branch_bottleneck_1')).toEqual({ entry: 'S', exit: 'N' });
	});

	it('gives no entry door for the first room after a trial, whose gate does not open back', () => {
		// dg_branch_bottleneck_1 (S, W, NE): NE>8 stays NE.
		expect(doorsOf('6', route, null, 'dg_branch_bottleneck_1')).toEqual({ entry: null, exit: 'NE' });
	});

	it('leaves a dead end by the door it entered through', () => {
		// rt_end_bottleneck has one door, NE; the reverse from 3 takes it.
		expect(doorsOf('4', route, null, 'rt_end_bottleneck')).toEqual({ entry: 'NE', exit: 'NE' });
	});

	it('takes the entry from the previous room when the route starts at the room', () => {
		// A route replanned from room 3 after the dead end 4. eh_quad_door
		// (SE, W, NW, N): N>4 to NW, NE>5 to N, NW>2 to W (cost 3; keeping N
		// on N would send NE to NW, two steps, cost 5).
		expect(doorsOf('3', ['3', '5', '6'], '4', 'eh_quad_door')).toEqual({ entry: 'NW', exit: 'N' });
	});

	it('normalizes against the variant asked for, not only the one resolvePreset picks', () => {
		// Room 14 has no area code and three Estate Walkways variants: no preset resolves.
		const room = july28.rooms.find((r) => r.id === '14')!;
		expect(resolvePreset(room)).toBeNull();
		// Own exits N>15, NE>16; the unknown reverse from 11 takes the door left over.
		expect(doorsOf('14', route, null, 'oh_branch')).toEqual({ entry: 'SE', exit: 'NE' });
		expect(doorsOf('14', route, null, 'oh_branch_bottleneck_2')).toEqual({ entry: 'S', exit: 'N' });
		// No variant: the layout's own direction, and the reverse stays unknown.
		expect(doorsOf('14', route, null, null)).toEqual({ entry: null, exit: 'NE' });
	});

	it('gives neither door for a room off the route, even one connected to the previous room', () => {
		// Room 7 is a dead end off 6, so a fallback to previous room 6 would find its reverse door.
		expect(doorsOf('7', route, '6', 'eh_end_bottleneck')).toEqual({ entry: null, exit: null });
	});

	// The compass exit was getNextDirection before the resolver; it must not move.
	const layouts = import.meta.glob('./__fixtures__/poelab-*.json', { eager: true, import: 'default' }) as Record<string, LabLayout>;
	for (const [path, layout] of Object.entries(layouts)) {
		it(`gives the compass the same exit as getNextDirection on every route step of ${path.split('/').pop()}`, () => {
			const state = loadLayout(createNavState(), layout);
			const planned = state.plannedRoute;
			expect(planned.length).toBeGreaterThan(1);
			for (let i = 0; i < planned.length; i++) {
				// The full route, and the route as replanned from this step.
				for (const plannedRoute of [planned, planned.slice(i)]) {
					const step = { ...state, currentRoom: planned[i], previousRoom: planned[i - 1] ?? null, plannedRoute };
					const room = state.roomById.get(planned[i])!;
					const doors = resolveRouteDoors(layout.rooms, plannedRoute, room.id, step.previousRoom, resolvePreset(room));
					expect(doors.exit, `${path} step ${i}`).toBe(getNextDirection(step));
				}
			}
		});
	}
});
