// @vitest-environment happy-dom
/**
 * The compass widget's secret-passage line, mounted in the client runtime over
 * a session whose navigation state is the real `loadLayout` of a poelab layout
 * with the player standing in one room.
 */
import { afterEach, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import LabCompassWidget from './LabCompassWidget.svelte';
import { LAB_SESSION, type LabSession } from './lab-session.svelte';
import { createNavState, loadLayout, type LabLayout } from './navigation';
import uber20260729 from './__fixtures__/poelab-prod-2026-07-29-uber.json';

vi.mock('@tauri-apps/api/core', () => ({ invoke: vi.fn(async () => null) }));

const july29 = uber20260729 as unknown as LabLayout;

let app: ReturnType<typeof mount> | null = null;
afterEach(async () => {
	if (app) await unmount(app);
	app = null;
	document.body.innerHTML = '';
});

/**
 * The compass's text lines (exit, then secret passage) with the player in
 * `roomId`, the planned route `route` and the compass `mode` its settings carry
 * (none: the default minimap mode).
 */
function textLines(layout: LabLayout, roomId: string, route: string[] = [], mode?: string): string[] {
	const navState = { ...loadLayout(createNavState(), layout), inLab: true, currentRoom: roomId, plannedRoute: route };
	const acquire = (hooks: { onSettings?: (settings: { mode: string }) => void }) => {
		if (mode) hooks.onSettings?.({ mode });
		return () => {};
	};
	const session = { navState, layoutLoaded: true, acquire } as unknown as LabSession;
	flushSync(() => {
		app = mount(LabCompassWidget, {
			target: document.body,
			props: { configMode: false, label: 'Compass' },
			context: new Map([[LAB_SESSION, session]])
		});
	});
	return [...document.querySelectorAll('.exit-text')].map((node) => node.textContent?.trim() ?? '');
}

/**
 * The 2026-07-29 layout with room 3's NE exit to room 4 dropped, so its secret
 * passage (C → 4) is the only connection to room 4 and room 5 is reached by NW.
 */
const passageOnly: LabLayout = {
	...july29,
	rooms: july29.rooms.map((r) => (r.id === '3' ? { ...r, exits: { C: '4', NW: '5' } } : r))
};

/** `passageOnly` with room 3's passage left unnamed, as poelab may serve it. */
const unnamed: LabLayout = {
	...passageOnly,
	rooms: passageOnly.rooms.map((r) => (r.id === '3' ? { ...r, secret_passage: undefined } : r))
};

it.each([
	{ room: '3', layout: passageOnly, lines: ['Secret passage: Fountain → room 4'] },
	{ room: '3', layout: unnamed, lines: ['Secret passage → room 4'] },
	{ room: '1', layout: july29, lines: [] }
])('keep:happy room $room off the route shows the secret-passage lines $lines', ({ room, layout, lines }) => {
	expect(textLines(layout, room)).toEqual(lines);
});

it.each([
	{ next: '4', lines: ['Secret passage: Fountain → room 4'] },
	{ next: '5', lines: ["Northwest Exit — aspirant's trial", 'Secret passage: Fountain → room 4'] }
])('keep:happy the route on to room $next names the secret passage once', ({ next, lines }) => {
	expect(textLines(passageOnly, '3', ['3', next])).toEqual(lines);
});

it('keep:happy the direction-mode compass still names the secret passage', () => {
	expect(textLines(passageOnly, '3', ['3', '5'], 'direction')).toEqual(['Secret passage: Fountain → room 4']);
});
