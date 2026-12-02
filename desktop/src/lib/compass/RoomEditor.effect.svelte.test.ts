// @vitest-environment happy-dom
/**
 * The room editor's pickers, mounted in the client runtime: the secret-passage
 * select shows the room's poelab passage name; the exit door selects send a
 * relabelled `exits` map. The server is the stubbed `fetch`, recording each
 * PATCH body.
 */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import RoomEditor from './RoomEditor.svelte';
import type { LabLayout, LabLayoutRoom } from './navigation';
import uber20260729 from './__fixtures__/poelab-prod-2026-07-29-uber.json';

const july29 = uber20260729 as unknown as LabLayout;

let app: ReturnType<typeof mount> | null = null;
let patches: Record<string, unknown>[] = [];
const originalFetch = globalThis.fetch;

afterEach(async () => {
	if (app) await unmount(app);
	app = null;
	document.body.innerHTML = '';
	globalThis.fetch = originalFetch;
	patches = [];
});

function mountEditor(room: LabLayoutRoom, rooms: LabLayoutRoom[] = july29.rooms): void {
	globalThis.fetch = vi.fn(async (_input: string | URL | Request, init?: RequestInit) => {
		patches.push(JSON.parse(String(init?.body)));
		return { ok: true, status: 200, json: async () => ({}) };
	}) as unknown as typeof fetch;
	flushSync(() => {
		app = mount(RoomEditor, {
			target: document.body,
			props: { room, rooms, route: [], previousRoom: null, serverUrl: '', difficulty: 'uber', onSave: () => {}, onClose: () => {} }
		});
	});
}

/** The secret-passage select: the editor's last picker. */
function secretSelect(): HTMLSelectElement {
	const selects = [...document.querySelectorAll<HTMLSelectElement>('select')];
	return selects[selects.length - 1];
}

const room3 = july29.rooms.find((r) => r.id === '3')!;

describe('RoomEditor secret passage', () => {
	// keep:critical — a plausible UI clear otherwise leaves the server's route intact.
	it('keep:critical sends an empty passage when None is saved on a marked room', async () => {
		mountEditor({ ...room3, secret_passage: 'Fountain' });
		const select = secretSelect();
		expect(select.value).toBe('Fountain');
		const none = [...select.options].find((option) => option.text === 'None')!;
		expect(none).toBeDefined();
		// happy-dom's :checked needs the same selectedIndex bridge as pickDoor.
		const query = select.querySelector.bind(select);
		vi.spyOn(select, 'querySelector').mockImplementation(((q: string) =>
			q === ':checked' ? (select.options[select.selectedIndex] ?? null) : query(q)) as typeof select.querySelector);
		select.value = none.value;
		flushSync(() => select.dispatchEvent(new Event('change', { bubbles: true })));
		expect(document.querySelector<HTMLButtonElement>('.save-btn')!.textContent?.trim()).toBe('Save for Everyone');
		expect(await savedPatch()).toHaveProperty('secret_passage', '');
	});

	it('keep:regression offers Fountain, the passage poelab names, to a room without one', () => {
		mountEditor({ ...room3, secret_passage: undefined });
		expect([...secretSelect().options].map((o) => o.value)).toContain('Fountain');
	});

	it('keep:regression shows a passage name the list lacks', () => {
		mountEditor({ ...room3, secret_passage: 'Sunken Stair' });
		const select = secretSelect();
		expect(select.options[select.selectedIndex]?.text).toBe('Sunken Stair');
	});
});

// 2026-11-29 Uber room 7 as poelab gave it: rt_quad (doors SE, W, NW, N) with
// the trial behind NW, which the owner reports is the wrong door.
const atrium: LabLayoutRoom = {
	id: '7', name: 'Basilica Atrium', areacode: 'rt_quad', x: '0', y: '0', contents: [],
	exits: { N: '9', W: '8', NW: '10', C: '12' },
};
const atriumRooms: LabLayoutRoom[] = [
	atrium,
	...[['8', 'Sepulchre Halls'], ['9', 'Basilica Halls'], ['10', "Aspirant's Trial"], ['12', 'Sanitorium Passage']].map(
		([id, name]) => ({ id, name, areacode: '', x: '0', y: '0', contents: [], exits: {} }),
	),
];

/** The door select of the exit row that leads to `roomId`. */
function exitSelect(roomId: string): HTMLSelectElement {
	const row = [...document.querySelectorAll<HTMLElement>('.exit-row')].find((r) => r.dataset.target === roomId);
	expect(row, `exit row to ${roomId}`).toBeDefined();
	return row!.querySelector('select')!;
}

function pickDoor(roomId: string, direction: string): void {
	const select = exitSelect(roomId);
	// happy-dom does not match ':checked' against option selectedness, which the
	// select binding reads; answer it from selectedIndex (as Select.effect.svelte.test.ts).
	const query = select.querySelector.bind(select);
	vi.spyOn(select, 'querySelector').mockImplementation(((q: string) =>
		q === ':checked' ? (select.options[select.selectedIndex] ?? null) : query(q)) as typeof select.querySelector);
	select.value = direction;
	flushSync(() => select.dispatchEvent(new Event('change', { bubbles: true })));
}

async function savedPatch(): Promise<Record<string, unknown>> {
	document.querySelector<HTMLButtonElement>('.save-btn')!.click();
	await vi.waitFor(() => expect(patches).toHaveLength(1));
	return patches[0];
}

describe('RoomEditor exit doors', () => {
	it('keep:happy sends the trial exit under the door it was moved to', async () => {
		mountEditor(atrium, atriumRooms);
		expect([...exitSelect('10').options].map((o) => o.value)).toEqual(['SE', 'W', 'NW', 'N']);
		pickDoor('10', 'SE');
		expect((await savedPatch()).exits).toEqual({ N: '9', W: '8', SE: '10' });
	});

	it('keep:happy swaps doors when an exit is moved onto a door another exit uses', async () => {
		mountEditor(atrium, atriumRooms);
		pickDoor('10', 'N');
		expect(exitSelect('9').value).toBe('NW');
		expect((await savedPatch()).exits).toEqual({ NW: '9', W: '8', N: '10' });
	});

	it('keep:happy leaves exits out of a save that moved no door', async () => {
		mountEditor(atrium, atriumRooms);
		expect(await savedPatch()).not.toHaveProperty('exits');
	});
});
