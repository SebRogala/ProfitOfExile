// @vitest-environment happy-dom
import { createRawSnippet, flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getVersion } from '@tauri-apps/api/app';
import { invoke } from '@tauri-apps/api/core';
import { check } from '@tauri-apps/plugin-updater';
import { entitlements, refreshEntitlements, registration, resetEntitlements } from '$lib/stores/entitlements.svelte';
import { serverBase } from '$lib/stores/server-base.svelte';
import { store, type AppStatus } from '$lib/stores/status.svelte';
import { BETA_MANIFEST_URL } from '$lib/updater/check';
import BetaGate from './BetaGate.svelte';
import IdentifyDialog from './IdentifyDialog.svelte';

vi.mock('@tauri-apps/api/app', () => ({ getVersion: vi.fn(async () => '0.12.0-beta.2') }));
vi.mock('@tauri-apps/api/core', () => ({ invoke: vi.fn() }));
vi.mock('@tauri-apps/plugin-updater', () => ({
	check: vi.fn(),
	Update: class {
		constructor(public metadata: { version: string }) {}
		get version() { return this.metadata.version; }
		async close() {}
	}
}));

const server = 'https://server.example.test';
const deviceId = 'synthetic-device';
const running = '0.12.0-beta.2';
const offered = '0.12.0-beta.3';
const alias = 'Test rig';
const user = { role: 'user', alias, channel: 'stable', features: ['temple'] };
const beta = { role: 'beta', alias, channel: 'beta', features: ['temple', 'merc', 'beta'] };
const editor = { ...beta, role: 'editor' };
const transportMessage = 'Server unreachable. Try again.';
const manualInstall = 'You are on a beta build; stable 0.12.0 will replace it. To leave sooner, install stable by hand.';
const fetchAtBoundary = vi.fn<typeof fetch>();
const components: ReturnType<typeof mount>[] = [];
let me: () => Promise<Response>;
let toggle: (request: RequestInit | undefined) => Promise<Response>;

function reply(body: unknown, status = 200): Promise<Response> {
	return Promise.resolve(new Response(JSON.stringify(body), { status }));
}

function button(name: string): HTMLButtonElement | undefined {
	return [...document.querySelectorAll('button')].find((candidate) => candidate.textContent?.trim() === name);
}

function requireButton(name: string): HTMLButtonElement {
	const candidate = button(name);
	if (!candidate) throw new Error(`Missing ${name} button in Identify Device`);
	return candidate;
}

function expectChannel(value: string) {
	expect(document.body.textContent?.replace(/\s+/g, ' ')).toContain(`Channel ${value}`);
}

function requests(path: string) {
	return fetchAtBoundary.mock.calls.filter(([url]) => url === `${server}/api/device/${path}`);
}

function expectBetaRequests(...values: boolean[]) {
	expect(requests('beta').map(([url, request]) => ({
		url,
		method: request?.method,
		headers: Object.fromEntries(new Headers(request?.headers).entries()),
		body: request?.body
	}))).toEqual(values.map((value) => ({
		url: `${server}/api/device/beta`,
		method: 'POST',
		headers: { 'content-type': 'application/json', 'x-device-id': deviceId, 'x-app-version': running },
		body: JSON.stringify({ beta: value })
	})));
}

function mountDialog() {
	components.push(mount(IdentifyDialog, { target: document.body, props: { open: true } }));
	flushSync();
}

async function openDialog(state: typeof registration.state = 'registered') {
	mountDialog();
	await vi.waitFor(() => expect(registration.state).toBe(state));
	flushSync();
}

async function expectText(text: string) {
	await vi.waitFor(() => expect(document.body.textContent).toContain(text));
}

beforeEach(() => {
	vi.resetAllMocks();
	vi.mocked(getVersion).mockResolvedValue(running);
	vi.mocked(check).mockResolvedValue(null);
	vi.mocked(invoke).mockImplementation(async (command) => {
		if (command === 'get_proxy_settings') {
			return { saved: '', inEffect: '', savedTrade: true, tradeInEffect: true, updaterProxy: '', blocked: '' };
		}
		if (command === 'check_update_from_endpoint') return { version: offered };
		throw new Error(`Unexpected native command: ${command}`);
	});
	serverBase.url = server;
	store.status = { device_id: deviceId, app_version: running } as AppStatus;
	me = () => reply(user);
	toggle = () => Promise.reject(new Error('Unexpected beta POST'));
	fetchAtBoundary.mockImplementation((url, request) => {
		if (url === `${server}/api/device/me`) return me();
		if (url === `${server}/api/device/beta`) return toggle(request);
		return Promise.reject(new Error(`Unexpected request: ${String(url)}`));
	});
	vi.stubGlobal('fetch', fetchAtBoundary);
});

afterEach(() => {
	for (const component of components.splice(0)) unmount(component);
	document.body.replaceChildren();
	resetEntitlements();
	serverBase.url = null;
	store.status = null;
	store.updateAvailable = false;
	store.updateVersion = '';
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

describe('Identify Device beta access', () => {
	it('keep:happy: applies both self-service choices in the open dialog', async () => {
		toggle = (request) => reply(request?.body === '{"beta":true}' ? beta : user);
		const children = createRawSnippet(() => ({ render: () => '<span>Beta tools fixture</span>' }));
		components.push(mount(BetaGate, { target: document.body, props: { children } }));
		await openDialog();
		const enable = requireButton('Enable beta');
		expectChannel('stable');
		expect(document.body.textContent).not.toContain('Beta tools fixture');
		expect(check).not.toHaveBeenCalled();

		enable.click();
		await expectText(`Beta enabled. Update v${offered} is available in Settings.`);

		expectBetaRequests(true);
		expectChannel('beta');
		expect(entitlements.channel).toBe('beta');
		expect(document.body.textContent).toContain('Beta tools fixture');
		expect(requests('me')).toHaveLength(1);
		expect(vi.mocked(check).mock.calls).toEqual([[]]);
		const nativeCalls = vi.mocked(invoke).mock.calls;
		const betaCheck = nativeCalls.findIndex(([command]) => command === 'check_update_from_endpoint');
		expect(nativeCalls[betaCheck]).toEqual(['check_update_from_endpoint', { endpoint: BETA_MANIFEST_URL }]);
		const postedAt = fetchAtBoundary.mock.invocationCallOrder[1];
		expect(vi.mocked(check).mock.invocationCallOrder[0]).toBeGreaterThan(postedAt);
		expect(vi.mocked(invoke).mock.invocationCallOrder[betaCheck]).toBeGreaterThan(postedAt);

		requireButton('Disable beta').click();
		await expectText('Beta disabled.');

		expectBetaRequests(true, false);
		expectChannel('stable');
		expect(entitlements.channel).toBe('stable');
		expect(document.body.textContent).toContain(manualInstall);
		expect(document.body.textContent).not.toContain('Beta tools fixture');
		expect(requireButton('Enable beta').disabled).toBe(false);
	});

	it.each([
		{ version: '0.12.0', betaHint: false },
		{ version: running, betaHint: true }
	])('keep:happy: presents Disable beta on $version', async ({ version, betaHint }) => {
		vi.mocked(getVersion).mockResolvedValue(version);
		me = () => reply(beta);
		await openDialog();
		expect(requireButton('Disable beta').disabled).toBe(false);
		await expectText('Hides beta tools and stops beta updates.');
		expect(document.body.textContent?.includes('This build stays until a newer stable ships; to leave sooner, install stable by hand.')).toBe(betaHint);
	});

	it.each([
		{ role: 'editor', message: 'Beta included with role editor' },
		{ role: 'admin', message: 'Beta included with role admin' },
		{ role: 'other', message: 'Channel set by the operator.' },
		{ role: '', message: 'Channel set by the operator.' }
	])('keep:happy: presents the operator-managed role "$role"', async ({ role, message }) => {
		me = () => reply({ ...editor, role });
		await openDialog();
		await expectText(message);
		expectChannel('beta');
		expect(button('Enable beta')).toBeUndefined();
		expect(button('Disable beta')).toBeUndefined();
	});

	it('keep:happy: requires an alias before enabling beta', async () => {
		me = () => reply({ ...user, alias: null });
		await openDialog('unregistered');
		expect(requireButton('Enable beta').disabled).toBe(true);
		await expectText('Register this device to join beta: set an alias below.');
	});

	it.each(['checking', 'unknown'] as const)('keep:happy: withholds channel controls while registration is %s', async (state) => {
		let release!: (response: Response) => void;
		const pending = new Promise<Response>((resolve) => { release = resolve; });
		me = () => state === 'checking' ? pending : reply({ role: 'user', channel: 'stable' });
		try {
			await openDialog(state);
			await vi.waitFor(() => expect(requests('me')).toHaveLength(1));
			expectChannel('—');
			expect(button('Enable beta')).toBeUndefined();
			expect(button('Disable beta')).toBeUndefined();
		} finally {
			me = () => reply(user);
			release(await me());
			await refreshEntitlements();
			await vi.waitFor(() => expect(registration.state).toBe('registered'));
		}
	});

	it.each([
		{ status: 409, message: 'This role is set by the operator; it can’t be changed here.', refresh: true },
		{ status: 403, message: 'This device can’t change its channel.', refresh: true },
		{ status: 404, message: 'This server doesn’t offer self-serve beta yet.', refresh: false },
		{ status: 500, message: 'Synthetic server error', refresh: false },
		{ status: 503, message: 'Server returned 503', refresh: false },
		{ status: 0, message: transportMessage, refresh: false }
	])('keep:happy: shows the beta POST error for status $status', async ({ status, message, refresh }) => {
		toggle = () => status === 0
			? Promise.reject(new TypeError('Network failure'))
			: reply(status === 503 ? {} : { error: 'Synthetic server error' }, status);
		await openDialog();
		if (refresh) me = () => reply(editor);

		requireButton('Enable beta').click();
		await expectText(message);

		expectBetaRequests(true);
		if (refresh) {
			await expectText('Beta included with role editor');
		} else {
			expect(requireButton('Enable beta').disabled).toBe(false);
			expect(requests('me')).toHaveLength(1);
		}
	});

	it('keep:happy: releases a stalled beta POST at 15 seconds', async () => {
		toggle = (request) => new Promise<Response>((_, reject) => {
			request?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true });
		});
		await openDialog();
		vi.useFakeTimers();

		requireButton('Enable beta').click();
		await vi.advanceTimersByTimeAsync(14_999);
		expect(requireButton('Enabling…').disabled).toBe(true);
		expect(requireButton('Enabling…').getAttribute('aria-busy')).toBe('true');

		await vi.advanceTimersByTimeAsync(1);
		flushSync();
		expect(document.body.textContent).toContain(transportMessage);
		expect(requireButton('Enable beta').disabled).toBe(false);
		expectBetaRequests(true);
	});

	it.each(['Enter', ' '])('keep:happy: the beta button keeps %j out of identify submission', async (key) => {
		await openDialog();
		const enable = requireButton('Enable beta');
		const input = document.querySelector<HTMLInputElement>('#identify-alias')!;
		input.value = 'A valid alias';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(requireButton('Identify').disabled).toBe(false);

		enable.focus();
		enable.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
		expect(requests('identify')).toEqual([]);
	});
});
