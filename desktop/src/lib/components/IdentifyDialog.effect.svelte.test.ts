// @vitest-environment happy-dom
import { createRawSnippet, flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getVersion } from '@tauri-apps/api/app';
import { invoke } from '@tauri-apps/api/core';
import { relaunch } from '@tauri-apps/plugin-process';
import { check, type DownloadEvent, type Update } from '@tauri-apps/plugin-updater';
import { entitlements, refreshEntitlements, registration, resetEntitlements } from '$lib/stores/entitlements.svelte';
import { serverBase } from '$lib/stores/server-base.svelte';
import { store, type AppStatus } from '$lib/stores/status.svelte';
import { BETA_MANIFEST_URL } from '$lib/updater/check';
import BetaGate from './BetaGate.svelte';
import IdentifyDialog from './IdentifyDialog.svelte';

vi.mock('@tauri-apps/api/app', () => ({ getVersion: vi.fn(async () => '0.12.0-beta.2') }));
vi.mock('@tauri-apps/api/core', () => ({ invoke: vi.fn() }));
vi.mock('@tauri-apps/plugin-process', () => ({ relaunch: vi.fn(async () => {}) }));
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
const olderStable = '0.11.5';
const alias = 'Test rig';
const user = { role: 'user', alias, channel: 'stable', features: ['temple'] };
const beta = { role: 'beta', alias, channel: 'beta', features: ['temple', 'merc', 'beta'] };
const editor = { ...beta, role: 'editor' };
const transportMessage = 'Server unreachable. Try again.';
const manualInstall = 'You are on a beta build; stable 0.12.0 will replace it. To leave sooner, install stable by hand.';
const stableSettingsWarning = 'Settings changed in the beta may be lost or reset to defaults.';
const fetchAtBoundary = vi.fn<typeof fetch>();
const components: ReturnType<typeof mount>[] = [];
let me: () => Promise<Response>;
let toggle: (request: RequestInit | undefined) => Promise<Response>;
let updaterProxy: string;
let blockedProxy: string;

function stableOffer(version = olderStable) {
	const update = {
		version,
		close: vi.fn(async () => {}),
		downloadAndInstall: vi.fn(async (_progress?: (event: DownloadEvent) => void) => {})
	};
	return { ...update, handle: update as unknown as Update };
}

function serveStable(...offers: Promise<Update | null>[]) {
	vi.mocked(check).mockImplementation(async (options) => options?.allowDowngrades === true
		? (offers.shift() ?? null)
		: null);
}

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
	updaterProxy = '';
	blockedProxy = '';
	vi.mocked(invoke).mockImplementation(async (command) => {
		if (command === 'get_proxy_settings') {
			return { saved: '', inEffect: '', savedTrade: true, tradeInEffect: true, updaterProxy, blocked: blockedProxy };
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
		const normalChecks = () => vi.mocked(check).mock.calls.filter(([options]) => !options?.allowDowngrades);
		expect(normalChecks()).toEqual([]);

		enable.click();
		await expectText(`Beta enabled. Update v${offered} is available in Settings.`);

		expectBetaRequests(true);
		expectChannel('beta');
		expect(entitlements.channel).toBe('beta');
		expect(document.body.textContent).toContain('Beta tools fixture');
		expect(requests('me')).toHaveLength(1);
		expect(normalChecks()).toEqual([[]]);
		const nativeCalls = vi.mocked(invoke).mock.calls;
		const betaCheck = nativeCalls.findIndex(([command]) => command === 'check_update_from_endpoint');
		expect(nativeCalls[betaCheck]).toEqual(['check_update_from_endpoint', { endpoint: BETA_MANIFEST_URL }]);
		const postedAt = fetchAtBoundary.mock.invocationCallOrder[1];
		const normalCheck = vi.mocked(check).mock.calls.findIndex(([options]) => !options?.allowDowngrades);
		expect(vi.mocked(check).mock.invocationCallOrder[normalCheck]).toBeGreaterThan(postedAt);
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
		expect(check).not.toHaveBeenCalled();
		expect(button('Install stable')).toBeUndefined();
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
			expect(button('Install stable')).toBeUndefined();
			expect(check).not.toHaveBeenCalled();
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

describe('Identify Device stable downgrade', () => {
	const downloadFailure = 'Synthetic download failure';
	const progressLine = 'Downloading… (2KB). The app restarts when done.';
	const replacementVersion = '0.11.4';

	async function withReopenedStableDownload(assertReopened: (failDownload: () => void) => Promise<void>) {
		const display = stableOffer();
		const install = stableOffer();
		const reopened = stableOffer(replacementVersion);
		let failDownload!: () => void;
		const download = new Promise<void>((resolve) => { failDownload = resolve; });
		install.downloadAndInstall.mockImplementation(async (progress) => {
			progress?.({ event: 'Started', data: { contentLength: 4096 } });
			progress?.({ event: 'Progress', data: { chunkLength: 2048 } });
			await download;
			throw new Error(downloadFailure);
		});
		serveStable(Promise.resolve(display.handle), Promise.resolve(install.handle), Promise.resolve(reopened.handle));
		const props = $state({ open: true });
		components.push(mount(IdentifyDialog, { target: document.body, props }));
		flushSync();

		try {
			await expectText(`v${olderStable}`);
			requireButton('Install stable').click();
			await expectText(progressLine);

			requireButton('Cancel').click();
			flushSync();
			expect(document.querySelector('.dialog')).toBeNull();
			props.open = false;
			flushSync();
			props.open = true;
			flushSync();
			await new Promise((resolve) => setTimeout(resolve, 0));
			flushSync();
			await assertReopened(failDownload);
		} finally {
			failDownload();
		}
	}

	it('keep:regression: a reopened dialog shows progress for the stable build being installed', async () => {
		await withReopenedStableDownload(async () => {
			await expectText(progressLine);
			const busy = requireButton('Installing…');
			expect(busy.disabled).toBe(true);
			expect(busy.getAttribute('aria-busy')).toBe('true');
			const box = busy.closest('.downgrade');
			expect(box?.textContent).toContain(`v${olderStable}`);
			expect(box?.textContent).not.toContain(`v${replacementVersion}`);
		});
	});

	it('keep:regression: a reopened dialog shows the failed stable install with Retry', async () => {
		await withReopenedStableDownload(async (failDownload) => {
			failDownload();

			await expectText(`⚠ Install failed: ${downloadFailure}. You stay on this beta build.`);
			const box = requireButton('Retry').closest('.downgrade');
			expect(box?.textContent).toContain(`v${olderStable}`);
			expect(box?.textContent).not.toContain(`v${replacementVersion}`);
			expect(relaunch).not.toHaveBeenCalled();
		});
	});

	it('keep:regression: reopening after a settled install failure shows a fresh stable offer', async () => {
		const display = stableOffer();
		const install = stableOffer();
		const reopened = stableOffer(replacementVersion);
		install.downloadAndInstall.mockRejectedValue(new Error(downloadFailure));
		serveStable(Promise.resolve(display.handle), Promise.resolve(install.handle), Promise.resolve(reopened.handle));
		const props = $state({ open: true });
		components.push(mount(IdentifyDialog, { target: document.body, props }));
		flushSync();

		await expectText(`v${olderStable}`);
		requireButton('Install stable').click();
		await expectText(`⚠ Install failed: ${downloadFailure}. You stay on this beta build.`);
		expect(check).toHaveBeenCalledTimes(2);

		requireButton('Cancel').click();
		flushSync();
		expect(document.querySelector('.dialog')).toBeNull();
		props.open = false;
		flushSync();
		props.open = true;
		flushSync();

		await vi.waitFor(() => expect({
			stableChecks: vi.mocked(check).mock.calls.filter(([options]) => options?.allowDowngrades).length,
			freshVersionShown: document.querySelector('.downgrade')?.textContent?.includes(`v${replacementVersion}`),
			installButtonShown: !!button('Install stable'),
			retryButtonShown: !!button('Retry'),
			staleErrorShown: document.body.textContent?.includes('⚠ Install failed')
		}).toEqual({
			stableChecks: 3,
			freshVersionShown: true,
			installButtonShown: true,
			retryButtonShown: false,
			staleErrorShown: false
		}));
	});

	it('keep:happy: installs the older stable offer through the explicit dialog action', async () => {
		const display = stableOffer();
		const install = stableOffer();
		let finish!: () => void;
		const download = new Promise<void>((resolve) => { finish = resolve; });
		install.downloadAndInstall.mockImplementation(async (progress) => {
			progress?.({ event: 'Started', data: { contentLength: 4096 } });
			progress?.({ event: 'Progress', data: { chunkLength: 2048 } });
			await download;
		});
		serveStable(Promise.resolve(display.handle), Promise.resolve(install.handle));
		await openDialog();

		try {
			await vi.waitFor(() => expect({
				action: button('Install stable')?.textContent?.trim(),
				versionShown: document.body.textContent?.includes(`v${olderStable}`)
			}).toEqual({ action: 'Install stable', versionShown: true }));
			await expectText('Optional downgrade: installs this older stable build, then the app restarts.');
			await expectText(stableSettingsWarning);
			await expectText(`You are on beta build ${running}; stable 0.12.0 replaces it when it ships.`);
			expect(document.body.textContent).not.toContain(manualInstall);
			expect(vi.mocked(check).mock.calls).toEqual([[{ allowDowngrades: true }]]);
			expect(display.downloadAndInstall).not.toHaveBeenCalled();
			expect(relaunch).not.toHaveBeenCalled();

			requireButton('Install stable').click();
			await expectText('Downloading… (2KB). The app restarts when done.');
			const busy = requireButton('Installing…');
			expect(busy.disabled).toBe(true);
			expect(busy.getAttribute('aria-busy')).toBe('true');
			expect(requireButton('Enable beta').disabled).toBe(true);
			expect(requireButton('Cancel').disabled).toBe(false);
			expect(vi.mocked(check).mock.calls).toEqual([
				[{ allowDowngrades: true }], [{ allowDowngrades: true }]
			]);
			expect(display.downloadAndInstall).not.toHaveBeenCalled();
			expect(relaunch).not.toHaveBeenCalled();

			finish();
			await vi.waitFor(() => expect(relaunch).toHaveBeenCalledTimes(1));
		} finally {
			finish();
		}
	});

	it('keep:happy: disabling beta reveals the stable offer in the open dialog', async () => {
		me = () => reply(beta);
		toggle = () => reply(user);
		const display = stableOffer();
		serveStable(Promise.resolve(display.handle));
		await openDialog();
		await expectText('This build stays until a newer stable ships; to leave sooner, install stable by hand.');
		expect(button('Install stable')).toBeUndefined();
		expect(check).not.toHaveBeenCalled();

		requireButton('Disable beta').click();

		await expectText('Beta disabled.');
		await expectText(`v${olderStable}`);
		expect(requireButton('Install stable').disabled).toBe(false);
		expectBetaRequests(false);
	});

	it('keep:happy: a landed unregistered user can view the proxied offer until closing the dialog', async () => {
		me = () => reply({ ...user, alias: null });
		updaterProxy = 'socks5h://127.0.0.1:1080';
		const display = stableOffer();
		serveStable(Promise.resolve(display.handle));
		await openDialog('unregistered');

		await expectText(`v${olderStable}`);
		expect(requireButton('Install stable').disabled).toBe(false);
		expect(vi.mocked(check).mock.calls).toEqual([[{ allowDowngrades: true, proxy: updaterProxy }]]);
		requireButton('Cancel').click();
		await vi.waitFor(() => expect(display.close).toHaveBeenCalledTimes(1));
	});

	it('keep:happy: closing before the manifest responds releases the late display handle', async () => {
		const display = stableOffer();
		let resolveOffer!: (offer: Update) => void;
		serveStable(new Promise<Update>((resolve) => { resolveOffer = resolve; }));
		await openDialog();
		try {
			await vi.waitFor(() => expect(check).toHaveBeenCalledWith({ allowDowngrades: true }));
			await expectText(manualInstall);
			expect(button('Install stable')).toBeUndefined();
			requireButton('Cancel').click();
		} finally {
			resolveOffer(display.handle);
		}
		await vi.waitFor(() => expect(display.close).toHaveBeenCalledTimes(1));
		expect(button('Install stable')).toBeUndefined();
	});

	it('keep:happy: closing the dialog releases the displayed offer handle', async () => {
		const display = stableOffer();
		serveStable(Promise.resolve(display.handle));
		await openDialog();
		await expectText(`v${olderStable}`);
		expect(display.close).not.toHaveBeenCalled();

		requireButton('Cancel').click();

		await vi.waitFor(() => expect(display.close).toHaveBeenCalledTimes(1));
	});

	it('keep:happy: a reopened dialog never shows the offer its closed session asked for', async () => {
		const props = $state({ open: true });
		const stale = stableOffer();
		const current = stableOffer('0.11.4');
		let resolveStale!: (offer: Update) => void;
		let resolveCurrent!: (offer: Update) => void;
		serveStable(
			new Promise<Update>((resolve) => { resolveStale = resolve; }),
			new Promise<Update>((resolve) => { resolveCurrent = resolve; })
		);
		components.push(mount(IdentifyDialog, { target: document.body, props }));
		flushSync();
		try {
			await vi.waitFor(() => expect(check).toHaveBeenCalledTimes(1));
			requireButton('Cancel').click();
			flushSync();
			props.open = false;
			flushSync();
			props.open = true;
			flushSync();
			await vi.waitFor(() => expect(check).toHaveBeenCalledTimes(2));

			resolveStale(stale.handle);
			await vi.waitFor(() => expect(stale.close).toHaveBeenCalledTimes(1));
			await expectText(manualInstall);
			expect(button('Install stable')).toBeUndefined();

			resolveCurrent(current.handle);
			await expectText('v0.11.4');
			expect(document.body.textContent).not.toContain(`v${olderStable}`);
			expect(current.close).not.toHaveBeenCalled();
		} finally {
			resolveStale(stale.handle);
			resolveCurrent(current.handle);
		}
	});

	it.each(['0.12.0', '0.11.5-beta.1'])('keep:happy: rejects and closes a %s downgrade offer', async (version) => {
		const display = stableOffer(version);
		serveStable(Promise.resolve(display.handle));
		await openDialog();

		await vi.waitFor(() => expect(display.close).toHaveBeenCalledTimes(1));
		await expectText(manualInstall);
		expect(button('Install stable')).toBeUndefined();
	});

	it.each([
		{ scenario: 'a stable running build', grant: user, version: '0.12.0', text: 'Beta builds may be unstable.' },
		{ scenario: 'the beta channel', grant: { ...user, channel: 'beta' }, version: running, text: 'Beta builds may be unstable.' },
		{ scenario: 'an operator-managed role', grant: { ...user, role: 'editor' }, version: running, text: 'Beta included with role editor' }
	])('keep:happy: withholds the downgrade check for $scenario', async ({ grant, version, text }) => {
		me = () => reply(grant);
		vi.mocked(getVersion).mockResolvedValue(version);
		serveStable(Promise.resolve(stableOffer().handle));
		await openDialog();
		await expectText(text);
		expect(check).not.toHaveBeenCalled();
		expect(button('Install stable')).toBeUndefined();
	});

	it('keep:happy: a blocked proxy leaves the manual hint without contacting the manifest', async () => {
		blockedProxy = 'Synthetic proxy rejection';
		serveStable(Promise.resolve(stableOffer().handle));
		await openDialog();
		await expectText(manualInstall);
		const proxyLookup = () => vi.mocked(invoke).mock.calls.findIndex(([command]) => command === 'get_proxy_settings');
		await vi.waitFor(() => expect(proxyLookup()).toBeGreaterThanOrEqual(0));
		await vi.mocked(invoke).mock.results[proxyLookup()].value;
		await new Promise((settled) => setTimeout(settled, 0));
		flushSync();
		expect(check).not.toHaveBeenCalled();
		expect(button('Install stable')).toBeUndefined();
		expect(document.body.textContent).toContain(manualInstall);
	});

	it.each([
		{ scenario: 'a failed download', reason: 'Synthetic download failure', missing: false },
		{ scenario: 'a vanished offer', reason: 'Stable build no longer offered', missing: true }
	])('keep:happy: Retry installs through the same action after $scenario', async ({ reason, missing }) => {
		const display = stableOffer();
		const failed = stableOffer();
		failed.downloadAndInstall.mockRejectedValue(new Error(reason));
		const retry = stableOffer();
		serveStable(Promise.resolve(display.handle), Promise.resolve(missing ? null : failed.handle), Promise.resolve(retry.handle));
		await openDialog();
		await expectText(`v${olderStable}`);

		requireButton('Install stable').click();

		await expectText(`⚠ Install failed: ${reason}. You stay on this beta build.`);
		expect(relaunch).not.toHaveBeenCalled();
		expect(requireButton('Enable beta').disabled).toBe(false);
		expect(document.body.textContent).toContain(stableSettingsWarning);
		requireButton('Retry').click();
		await vi.waitFor(() => expect(relaunch).toHaveBeenCalledTimes(1));
		expect(retry.downloadAndInstall).toHaveBeenCalledTimes(1);
	});
});
