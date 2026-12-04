// @vitest-environment happy-dom
/**
 * The real (app) layout mounted on a cold start: identity (`/api/device/me`)
 * has been asked and has not answered, so entitlements are at their default
 * (no features). Rust is the stubbed `invoke`; every module overlay window is
 * a fake that records the desired state the layout drove it to.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { AppStatus } from '$lib/stores/status.svelte';

const h = vi.hoisted(() => ({
	/** Every `setDesired` value per window label, in order. */
	desired: {} as Record<string, boolean[]>,
	/** A page stand-in: a component that draws only `<span data-page=name>`. */
	marker: (name: string) => (anchor: Comment) => {
		const el = document.createElement('span');
		el.setAttribute('data-page', name);
		anchor.before(el);
	}
}));

const fetchDeviceMe = vi.fn(() => new Promise<unknown>(() => {}));

const STATUS: AppStatus = {
	state: 'idle',
	app_version: '0.0.0-test',
	pair_code: '',
	detected_gems: [],
	client_txt_path: '',
	client_txt_exists: false,
	server_url: '',
	sidebar_open: true,
	game_focused: false,
	trade_stale_warn_secs: 0,
	trade_stale_critical_secs: 0,
	trade_auto_refresh_secs: 0,
	auto_trade_enabled: false,
	device_id: 'poe-549-test-device',
	device_id_dev_salt: false,
	font_session_rounds: 0,
	ocr_language_warning: null,
	proxy_error: null
};

vi.mock('@tauri-apps/api/core', () => ({
	invoke: vi.fn(async (cmd: string) => {
		if (cmd === 'get_ui_prefs') return { navView: 'temple' };
		if (cmd === 'get_status') return STATUS;
		if (cmd === 'get_logs') return [];
		if (cmd === 'get_privacy_state') {
			return { currentRevision: 1, acceptedRevision: 1_000_000, accepted: true, persisted: true };
		}
		return undefined;
	})
}));
vi.mock('@tauri-apps/api/event', () => ({
	listen: vi.fn(async () => () => {}),
	emitTo: vi.fn(async () => {})
}));
vi.mock('@tauri-apps/api/webviewWindow', () => ({
	getCurrentWebviewWindow: () => ({ listen: async () => () => {}, emit: async () => {} })
}));
vi.mock('$lib/overlay/widget-window', () => ({
	createWidgetWindow: (o: { label: string; moduleId: string }) => {
		const desired: boolean[] = (h.desired[o.label] = []);
		return {
			label: o.label,
			moduleId: o.moduleId,
			driver: { setDesired: (d: boolean) => desired.push(d), built: () => false },
			configTarget: { label: o.label, built: () => false },
			onGameMonitorChanged: () => {},
			onRebuildRequest: () => {},
			log: () => {}
		};
	}
}));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), fetchDeviceMe }));
vi.mock('$lib/stores/ssot.svelte', async (orig) => ({
	...(await orig<typeof import('$lib/stores/ssot.svelte')>()),
	startSsotStore: () => () => {}
}));
vi.mock('$lib/stores/mercure.svelte', async (orig) => ({
	...(await orig<typeof import('$lib/stores/mercure.svelte')>()),
	startMercureStore: () => () => {}
}));
vi.mock('$lib/stores/divine-rate.svelte', async (orig) => ({
	...(await orig<typeof import('$lib/stores/divine-rate.svelte')>()),
	initDivineRateStore: () => () => {}
}));
vi.mock('$lib/stores/number-format.svelte', async (orig) => ({
	...(await orig<typeof import('$lib/stores/number-format.svelte')>()),
	initNumberFormatStore: () => {}
}));
vi.mock('$lib/tools/exchange-read.svelte', async (orig) => ({
	...(await orig<typeof import('$lib/tools/exchange-read.svelte')>()),
	startExchangeReadStore: () => () => {}
}));
vi.mock('$lib/run-recorder', async (orig) => ({
	...(await orig<typeof import('$lib/run-recorder')>()),
	startRunRecorder: () => {}
}));
vi.mock('$lib/pages/LabPage.svelte', () => ({ default: h.marker('lab') }));
vi.mock('$lib/pages/SettingsPage.svelte', () => ({ default: h.marker('settings') }));
vi.mock('$lib/pages/MercenariesPage.svelte', () => ({ default: h.marker('mercenaries') }));
vi.mock('$lib/pages/TemplePage.svelte', () => ({ default: h.marker('temple') }));
vi.mock('$lib/pages/CurrencyExchangePage.svelte', () => ({ default: h.marker('currency-exchange') }));
vi.mock('$lib/pages/HarvestFlippingPage.svelte', () => ({ default: h.marker('harvest-flipping') }));
vi.mock('$lib/pages/ChaosDivPage.svelte', () => ({ default: h.marker('chaos-div') }));
vi.mock('$lib/pages/BossLootPage.svelte', () => ({ default: h.marker('boss-loot') }));
vi.mock('$lib/pages/DevPage.svelte', () => ({ default: h.marker('dev') }));

let svelte: typeof import('svelte');
let Layout: typeof import('./+layout.svelte').default;
let ssot: typeof import('$lib/stores/ssot.svelte').ssot;
let entitlements: typeof import('$lib/stores/entitlements.svelte').entitlements;
let manager: typeof import('$lib/overlay/manager');
let app: ReturnType<typeof import('svelte').mount> | null = null;

beforeEach(async () => {
	vi.resetModules();
	fetchDeviceMe.mockClear();
	for (const k of Object.keys(h.desired)) delete h.desired[k];
	vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
	vi.useFakeTimers();
	[svelte, Layout, { ssot }, { entitlements }, manager] = await Promise.all([
		import('svelte'),
		import('./+layout.svelte').then((m) => m.default),
		import('$lib/stores/ssot.svelte'),
		import('$lib/stores/entitlements.svelte'),
		import('$lib/overlay/manager')
	]);
});

afterEach(() => {
	if (app) svelte.unmount(app);
	app = null;
	document.body.innerHTML = '';
	vi.clearAllTimers();
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.resetModules();
});

/** Mount the real layout, set the module flags, and settle while identity stays pending. */
async function coldStart(modules: Record<string, boolean>): Promise<void> {
	app = svelte.mount(Layout, {
		target: document.body,
		props: { children: svelte.createRawSnippet(() => ({ render: () => '<span></span>' })) }
	});
	ssot.modules = modules;
	await vi.waitFor(() => expect(fetchDeviceMe).toHaveBeenCalled());
	await vi.advanceTimersByTimeAsync(0);
	svelte.flushSync();
	expect(entitlements.features).toEqual([]);
}

const pageWrapper = (name: string) => document.querySelector(`[data-page="${name}"]`)?.parentElement ?? null;

describe('(app) layout on a cold start with identity pending', () => {
	it('keep:regression POE-549 shows the persisted Temple view, not the Lab fallback', async () => {
		await coldStart({});
		expect(pageWrapper('temple'), 'Temple page not mounted').not.toBeNull();
		expect(pageWrapper('temple')!.classList.contains('view-hidden')).toBe(false);
		expect(pageWrapper('lab')!.classList.contains('view-hidden')).toBe(true);
	});

	it('keep:regression POE-549 raises the temple overlay when the Temple reader is on', async () => {
		await coldStart({ temple: true });
		expect(h.desired[manager.TEMPLE_WINDOW_LABEL]?.at(-1)).toBe(true);
	});

	it('keep:critical leaves Mercenaries, Exchange and beta modules hidden (else every stable device silently gets them)', async () => {
		await coldStart({ mercenary: true, boss_loot: true });
		expect(h.desired[manager.MERCENARY_WINDOW_LABEL] ?? []).not.toContain(true);
		expect(h.desired[manager.LOOT_WINDOW_LABEL] ?? []).not.toContain(true);
		for (const page of ['mercenaries', 'currency-exchange', 'harvest-flipping', 'chaos-div', 'boss-loot']) {
			expect(document.querySelector(`[data-page="${page}"]`), page).toBeNull();
		}
	});
});
