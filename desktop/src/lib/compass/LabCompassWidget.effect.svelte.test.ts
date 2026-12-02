// @vitest-environment happy-dom
/**
 * The compass widget's secret-passage lines, mounted in the client runtime over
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
 * Read each text-bearing element in the exit and secret-passage blocks.
 * The whole block counts as one line if it renders the text in one element.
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
	return [...document.querySelectorAll('.exit-text')].flatMap((block) =>
		[block, ...block.querySelectorAll('*')]
			.filter((element) => [...element.childNodes].some(
				(node) => node.nodeType === Node.TEXT_NODE && node.textContent?.trim()
			))
			.map((element) => element.textContent?.trim() ?? '')
	);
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

const missingTarget: LabLayout = {
	...passageOnly,
	rooms: passageOnly.rooms.filter((r) => r.id !== '4')
};

const namedPassageLines = ['Secret passage', 'Fountain', '→ mansion annex (4)'];

it.each([
	{ room: '3', layout: passageOnly, scenario: 'a named passage', lines: namedPassageLines },
	{ room: '3', layout: unnamed, scenario: 'an unnamed passage', lines: ['Secret passage', '→ mansion annex (4)'] },
	{ room: '1', layout: july29, scenario: 'no passage', lines: [] },
	{ room: '3', layout: missingTarget, scenario: 'a missing target room', lines: ['Secret passage', 'Fountain', '→ room 4'] }
])('keep:happy shows the expected lines off the route with $scenario', ({ room, layout, lines }) => {
	expect(textLines(layout, room)).toEqual(lines);
});

it.each([
	{ next: '4', lines: namedPassageLines },
	{ next: '5', lines: ["Northwest Exit — aspirant's trial", ...namedPassageLines] }
])('keep:happy the route on to room $next names the secret passage once', ({ next, lines }) => {
	expect(textLines(passageOnly, '3', ['3', next])).toEqual(lines);
});

it('keep:happy the direction-mode compass still names the secret passage', () => {
	expect(textLines(passageOnly, '3', ['3', '5'], 'direction')).toEqual(namedPassageLines);
});
