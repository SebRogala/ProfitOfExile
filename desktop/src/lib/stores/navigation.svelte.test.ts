import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { VIEW_PATHS, type View } from './navigation.svelte';

/**
 * `viewToPath` and `go` are two halves of one mapping, and the round-trip alone
 * cannot catch a wrong-but-absorbed path: if `viewToPath('mercenaries')` returned
 * '/mercs', `go` would fall through to 'lab' — a round-trip test would fail, but
 * one that only pinned `go('/mercenaries')` would not. So the exact string is
 * pinned per view as well.
 *
 * The store now reads and writes the `navView` preference (POE-187), which makes
 * two things true for every test here. The pref module reaches Rust through
 * `invoke`, so it is mocked. And both modules hold module-level state — the
 * pref's loaded map, its per-key dirty flag — so each test imports a fresh store
 * rather than inheriting whatever the previous one parked it on.
 *
 * A fresh module is not enough on its own: `vi.resetModules()` does not reset
 * the `invoke` mock, and a `go` schedules its `set_ui_pref` write on a 300 ms
 * timer that outlives its test. On real timers that write lands in whichever
 * later test is running when the wall clock reaches 300 ms — under a loaded
 * full-suite run, the `persists …` tests below, which then saw an extra
 * `navView` write (reproduced by delaying one of them 350 ms). So every test
 * runs on fake timers and `afterEach` drops whatever is still pending.
 */
vi.mock('@tauri-apps/api/core', () => ({ invoke: vi.fn(async () => ({})) }));

type Store = typeof import('./navigation.svelte');

/**
 * Every view this build has, read off the source table rather than hand-listed:
 * a View added with a `VIEW_PATHS` entry gets covered without anyone having to
 * remember to extend this file. Taken from the statically imported module — the
 * table is a constant, so it is the same one every re-imported instance holds.
 */
const views = Object.keys(VIEW_PATHS) as View[];

let invokeMock: ReturnType<typeof vi.mocked<typeof import('@tauri-apps/api/core').invoke>>;

beforeEach(async () => {
	vi.resetModules();
	vi.clearAllMocks();
	vi.useFakeTimers();
	const core = await import('@tauri-apps/api/core');
	invokeMock = vi.mocked(core.invoke);
});

afterEach(() => {
	vi.clearAllTimers();
	vi.useRealTimers();
});

/** Calls of one Tauri command, optionally scoped to a preference key, in order. */
function callsOf(command: string, key?: string): unknown[] {
	return invokeMock.mock.calls
		.filter((c) => c[0] === command)
		.map((c) => c[1])
		.filter((args) => key === undefined || (args as { key?: string })?.key === key);
}

/** Drain the prefs load's promise chain (timers are fake in every test). */
async function settle(): Promise<void> {
	await vi.advanceTimersByTimeAsync(0);
}

/** A fresh store whose prefs load has already answered with `prefs`. */
async function loadStoreWith(prefs: Record<string, string>): Promise<Store> {
	invokeMock.mockImplementation(async (command: string) =>
		command === 'get_ui_prefs' ? prefs : undefined,
	);
	const mod = await import('./navigation.svelte');
	await settle();
	return mod;
}

/**
 * A fresh store whose prefs load is still in flight. `deliver` lands the stored
 * map and returns once the store has seen it — the launch window in which the
 * user can already click a tool.
 */
async function loadStorePending(): Promise<{
	mod: Store;
	deliver: (prefs: Record<string, string>) => Promise<void>;
}> {
	let respond: (prefs: Record<string, string>) => void = () => {};
	invokeMock.mockImplementation((command: string) => {
		if (command === 'get_ui_prefs') {
			return new Promise<Record<string, string>>((resolve) => {
				respond = resolve;
			});
		}
		return Promise.resolve(undefined);
	});
	const mod = await import('./navigation.svelte');
	return {
		mod,
		deliver: async (prefs) => {
			respond(prefs);
			await settle();
		},
	};
}

describe('parseView', () => {
	it.each(views)("keeps '%s', which is a view this build has", async (view) => {
		const { parseView } = await loadStoreWith({});
		expect(parseView(view)).toBe(view);
	});

	it("falls back to 'lab' for a name no view claims", async () => {
		const { parseView } = await loadStoreWith({});
		// A pref written by a build whose view this one dropped.
		expect(parseView('compass')).toBe('lab');
	});

	it("falls back to 'lab' for 'dev' when the build is not a dev build", async () => {
		// The layout renders the Dev page only under import.meta.env.DEV, so a
		// release build restoring a dev-session pref would open on a blank pane.
		vi.stubEnv('DEV', false);
		try {
			const { parseView } = await loadStoreWith({});
			expect(parseView('dev')).toBe('lab');
		} finally {
			vi.unstubAllEnvs();
		}
	});

	it("falls back to 'lab' for the empty string", async () => {
		const { parseView } = await loadStoreWith({});
		expect(parseView('')).toBe('lab');
	});

	it("falls back to 'lab' for an Object.prototype key", async () => {
		const { parseView } = await loadStoreWith({});
		// `raw in VIEW_PATHS` would accept this and hand the layout a value that
		// matches no page, blanking the app.
		expect(parseView('constructor')).toBe('lab');
	});
});

describe('viewToPath', () => {
	it("maps 'boss-loot' to '/boss-loot'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('boss-loot' as View)).toBe('/boss-loot');
	});
	it("maps 'lab' to '/' — the root path, not '/lab'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('lab')).toBe('/');
	});

	it("maps 'settings' to '/settings'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('settings')).toBe('/settings');
	});

	it("maps 'dev' to '/dev'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('dev')).toBe('/dev');
	});

	it("maps 'mercenaries' to '/mercenaries'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('mercenaries')).toBe('/mercenaries');
	});

	it("maps 'temple' to '/temple'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('temple')).toBe('/temple');
	});

	it("maps 'currency-exchange' to '/currency-exchange'", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('currency-exchange')).toBe('/currency-exchange');
	});

	it("maps 'harvest-flipping' to '/harvest-flipping', the path both Sidebar buttons go to", async () => {
		const { viewToPath } = await loadStoreWith({});
		expect(viewToPath('harvest-flipping')).toBe('/harvest-flipping');
	});
});

describe('go', () => {
	it("selects 'boss-loot' from the literal Sidebar path '/boss-loot'", async () => {
		const mod = await loadStoreWith({ navView: 'lab' });
		mod.nav.go('/boss-loot');
		expect(mod.nav.view).toBe('boss-loot');
	});
	/**
	 * A store parked on a view other than `view`, so a pass proves `go` wrote it.
	 * The seed is the STORED pref, not a `go` call: seeding through the same
	 * function under test would let one broken mapping satisfy both halves.
	 */
	function storeSeededAwayFrom(view: View): Promise<Store> {
		return loadStoreWith({ navView: view === 'lab' ? 'settings' : 'lab' });
	}

	it.each(views)("selects '%s' from the path viewToPath gives for it", async (view) => {
		const mod = await storeSeededAwayFrom(view);
		mod.nav.go(mod.viewToPath(view));
		expect(mod.nav.view).toBe(view);
	});

	it("selects 'harvest-flipping' from the literal Sidebar path '/harvest-flipping'", async () => {
		const mod = await loadStoreWith({ navView: 'lab' });
		mod.nav.go('/harvest-flipping');
		expect(mod.nav.view).toBe('harvest-flipping');
	});

	it("falls back to 'lab' for a path no view claims", async () => {
		const mod = await storeSeededAwayFrom('lab');
		mod.nav.go('/mercs');
		expect(mod.nav.view).toBe('lab');
	});

	it("falls back to 'lab' for the empty path", async () => {
		const mod = await storeSeededAwayFrom('lab');
		mod.nav.go('');
		expect(mod.nav.view).toBe('lab');
	});

	it("falls back to 'lab' for a path naming an Object.prototype key", async () => {
		const mod = await storeSeededAwayFrom('lab');
		// An object lookup would answer with `Object.prototype.constructor` here,
		// which `?? 'lab'` does not catch because it is not nullish.
		mod.nav.go('constructor');
		expect(mod.nav.view).toBe('lab');
	});

	// keep:critical — the persisted navView is the only observable for a wrong or
	// inherited-property write, which would restore the wrong view at next launch.
	it('persists the view name under the navView key, not the path', async () => {
		const mod = await loadStoreWith({});
		mod.nav.go('/temple');
		// Writes are debounced per key inside prefs.svelte.ts; draining the pending
		// debounce may also flush unrelated keys, so count only navigation writes.
		await vi.runOnlyPendingTimersAsync();
		expect(callsOf('set_ui_pref', 'navView')).toEqual([{ key: 'navView', value: 'temple' }]);
	});

	// keep:critical — the persisted navView is the only observable for a wrong or
	// inherited-property write, which would restore the wrong view at next launch.
	it("persists 'lab' for a path no view claims, not the unmapped path", async () => {
		// Validate-on-read hides a bad write from `nav.view`, so the only place a
		// missing fallback shows is what the next launch restores from.
		const mod = await loadStoreWith({});
		mod.nav.go('/mercs');
		await vi.runOnlyPendingTimersAsync();
		expect(callsOf('set_ui_pref', 'navView')).toEqual([{ key: 'navView', value: 'lab' }]);
	});

	// keep:critical — the persisted navView is the only observable for a wrong or
	// inherited-property write, which would restore the wrong view at next launch.
	it("persists 'lab' for an Object.prototype path, not an inherited function", async () => {
		// The read-side twin above passes even under an object-lookup `go`,
		// because `parseView` narrows the bad value back to 'lab'. What the
		// STORE was asked to write is the only observable that catches it.
		const mod = await loadStoreWith({});
		mod.nav.go('constructor');
		await vi.runOnlyPendingTimersAsync();
		expect(callsOf('set_ui_pref', 'navView')).toEqual([{ key: 'navView', value: 'lab' }]);
	});
});

async function sidebar(open: boolean, beta: boolean, enabled = false): Promise<string> {
	const { render } = await import('svelte/server');
	const { default: Sidebar } = await import('$lib/components/Sidebar.svelte');
	const { entitlements } = await import('./entitlements.svelte');
	const { ssot } = await import('./ssot.svelte');
	entitlements.features = beta ? ['beta'] : [];
	ssot.modules = { boss_loot: enabled };
	return render(Sidebar, { props: { open, currentPath: '/boss-loot', onToggle: () => {} } }).body;
}

describe('Boss loot sidebar', () => {

	it.each([true, false])('shows Boss loot navigation with beta when expanded=%s', async (open) => {
		const html = await sidebar(open, true);
		expect(html).toMatch(open ? /nav-item[^\"]* active[^>]*>.*?<img src="\/boss-loot-icon\.png".*?Boss loot/s : /collapsed-item[^\"]* active[^>]*title="Boss loot"/);
	});

	it.each([true, false])('omits Boss loot without beta when expanded=%s', async (open) => {
		const html = await sidebar(open, false);
		expect(html).not.toContain('Boss loot');
	});

	it.each([true, false])('replaces the Bosses placeholder when expanded=%s', async (open) => {
		const html = await sidebar(open, false);
		expect(html).not.toContain('Bosses');
	});

	it.each([true, false])('shows the module title when expanded=%s', async (open) => {
		const html = await sidebar(open, true);
		expect(html).toContain('Boss loot: the capture shortcut AND the confirmation overlay. The Boss loot page stays browsable either way.');
	});

	it.each([true, false])('shows module off when expanded=%s', async (open) => {
		const html = await sidebar(open, true);
		const module = html.match(/<button[^>]*title="Boss loot:[^>]*>.*?<\/button>/s)?.[0] ?? '';
		expect(module).toMatch(open ? /mode[^\"]* off[^>]*>off<\/span>/ : /indicator[^\"]* off[^>]*><\/span>/);
	});

	it.each([true, false])('shows module on when expanded=%s', async (open) => {
		const html = await sidebar(open, true, true);
		const module = html.match(/<button[^>]*title="Boss loot:[^>]*>.*?<\/button>/s)?.[0] ?? '';
		expect(module).toMatch(open ? /mode[^\"]* always[^>]*>on<\/span>/ : /indicator[^\"]* always[^>]*><\/span>/);
	});
});

describe('restoring the last view on launch', () => {
	it('opens on the stored view once the prefs load lands', async () => {
		const mod = await loadStoreWith({ navView: 'temple' });
		expect(mod.nav.view).toBe('temple');
	});

	it("opens on 'lab' while the prefs load is still in flight", async () => {
		// The first paint happens here, before Rust has answered: every window
		// starts on Lab and only moves if the stored value says otherwise.
		const { mod } = await loadStorePending();
		expect(mod.nav.view).toBe('lab');
	});

	it("opens on 'lab' when the stored view is not one this build has", async () => {
		const mod = await loadStoreWith({ navView: 'compass' });
		expect(mod.nav.view).toBe('lab');
	});

	it("opens on 'lab' when nothing was ever stored", async () => {
		const mod = await loadStoreWith({});
		expect(mod.nav.view).toBe('lab');
	});

	it("opens on 'lab' when the prefs load fails outright", async () => {
		// A settings file Rust cannot read must cost the user their last tab, not
		// the whole app.
		invokeMock.mockImplementation(async (command: string) => {
			if (command === 'get_ui_prefs') throw new Error('settings file unreadable');
			return undefined;
		});
		const mod = await import('./navigation.svelte');
		await settle();
		expect(mod.nav.view).toBe('lab');
	});
});

describe('a pick made before the prefs load lands', () => {
	it('survives the stored view arriving afterwards', async () => {
		const { mod, deliver } = await loadStorePending();
		mod.nav.go('/mercenaries');
		await deliver({ navView: 'temple' });
		// The load must not drag the user off the tool they just clicked.
		expect(mod.nav.view).toBe('mercenaries');
	});

	it("survives even when the pick is 'lab', the value it started on", async () => {
		const { mod, deliver } = await loadStorePending();
		// Nothing about the rune changes here, so only the pref's dirty flag
		// records that the user chose — without it the stored view wins.
		mod.nav.go('/');
		await deliver({ navView: 'temple' });
		expect(mod.nav.view).toBe('lab');
	});

	it('does not block a stored view when the user picked nothing', async () => {
		// The counterpart: the pre-load rule must not latch the default for
		// everyone who launches and waits.
		const { mod, deliver } = await loadStorePending();
		await deliver({ navView: 'temple' });
		expect(mod.nav.view).toBe('temple');
	});
});

describe('test isolation', () => {
	// These two run in order. The first leaves a debounced write pending; the
	// second waits past the debounce on the real clock and must not receive it.
	// On real timers the first test's write fires into the second.
	// keep:regression — POE-250 flake repro
	it('leaves a navView write pending when it ends', async () => {
		const mod = await loadStoreWith({});
		mod.nav.go('/settings');
		expect(callsOf('set_ui_pref')).toEqual([]);
	});

	// keep:regression — POE-250 flake repro
	it("does not receive the previous test's pending navView write", async () => {
		await loadStoreWith({});
		vi.useRealTimers();
		await new Promise((resolve) => setTimeout(resolve, 350));
		expect(callsOf('set_ui_pref')).toEqual([]);
	});
});

describe('Temple sidebar (POE-549)', () => {
	// keep:regression — POE-549, Operator-reported: "Alva module is not present
	// right away the same way as lab, only after identity loads." With no
	// features granted yet (cold start, /api/device/me unanswered), Temple must
	// already be in the sidebar like Lab.
	it.each([true, false])('keep:regression shows the Temple entry and reader switch with no features when expanded=%s', async (open) => {
		const html = await sidebar(open, false);
		expect(html).toMatch(open ? /<button\b[^>]*\sclass="nav-item(?:\s[^"]*)?"[^>]*>(?:(?!<\/button>).)*<span>Temple<\/span>/s : /title="Temple of Atzoatl"/);
		expect(html).toMatch(/<button[^>]*title="Temple reader:/);
	});

	// keep:critical — silent consequence: a gate removal that also unhides
	// Mercenaries, Currency Exchange or a beta module ships a hidden module to
	// every stable device with no error.
	it.each([true, false])('keep:critical keeps Mercenaries, Exchange and beta modules hidden with no features when expanded=%s', async (open) => {
		const html = await sidebar(open, false);
		for (const hidden of ['Mercenaries', 'Currency Exchange', 'Harvest Flipping', 'Merc OCR', 'Boss loot']) {
			expect(html).not.toContain(hidden);
		}
	});
});
