// @vitest-environment happy-dom
/**
 * The room editor's secret-passage picker, mounted in the client runtime: the
 * select shows the room's poelab passage name.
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
