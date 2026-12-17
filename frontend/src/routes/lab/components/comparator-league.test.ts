import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount, unmount, flushSync, tick } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import Comparator from './Comparator.svelte';

const name = 'Kinetic Blast of Clustering';
const compareRow = {
	name, variant: '20/20', color: 'BLUE', confidence: 'OK', roi: 80, roiPercent: 400,
	weightedRoi: 70, signal: 'STABLE', cv: 0, windowSignal: 'HOLD', advancedSignal: '',
	liquidityTier: 'HIGH', transListings: 30, transVelocity: 0, baseListings: 20,
	baseVelocity: 0, basePrice: 20, transPrice: 100, sparkline: [], sparklineListings: [],
	signalHistory: [], priceTier: 'TOP', lowConfidence: false, tierAction: '', sellUrgency: '',
	sellReason: '', sellability: 80, sellabilityLabel: 'SAFE', low7d: 0, high7d: 0, histPosition: 0,
	sellConfidence: '', tradeConfidenceNote: '', gcpRecipeCost: 10, gcpRecipeBase: 5, gcpRecipeSaves: 10,
	baseName: '', recommendation: 'BEST', transfiguredName: name, gemColor: 'BLUE', transfiguredPrice: 100
};

/** A cache hit whose only listing prices the gem at 123c — the rendered marker of a written trade result. */
function tradeHit(league: string) {
	return Response.json({
		gem: name, variant: '20/20', league, total: 1, priceFloor: 123, priceCeiling: 123, priceSpread: 0,
		medianTop10: 123, medianTop3: 123, divinePrice: 200, tradeUrl: '', fetchedAt: new Date().toISOString(),
		signals: {}, listings: [{ price: 123, currency: 'chaos', chaosPrice: 123,indexedAt: new Date().toISOString(), gemLevel: 20, gemQuality: 20 }]
	});
}
const cacheMiss = () => new Response(null, { status: 204 });

/** Each cache-only trade lookup takes the next queued answer; a pending one resolves when the test says so. */
let lookups: Array<Promise<Response>> = [];
function serve(lookup?: (request: RequestInit | undefined) => Response, row = compareRow) {
	vi.stubGlobal('fetch', vi.fn(async (input: string | URL | Request, request?: RequestInit) => {
		const url = new URL(String(input), window.location.origin);
		switch (url.pathname) {
			case '/api/analysis/gems/names': return Response.json({ names: [name] });
			case '/api/analysis/compare': return Response.json({ data: [row] });
			case '/api/trade/lookup': {
				if (lookup) return lookup(request);
				const next = lookups.shift();
				if (!next) throw new Error('Unplanned trade lookup');
				return next;
			}
			default:
				if (url.pathname.includes('history')) return Response.json({ data: [] });
				throw new Error(`Unexpected request ${url.pathname}`);
		}
	}));
}
function pending() {
	let resolve!: (r: Response) => void;
	lookups.push(new Promise<Response>((r) => { resolve = r; }));
	return resolve;
}

const mounted: ReturnType<typeof mount>[] = [];
/** Mounts with a reactive `league` prop: the getter reads a SvelteMap, so `setLeague` re-runs the component's effects. */
function attach(league: string, labMode: 'normal' | 'dedication' = 'normal') {
	const props = new SvelteMap([['league', league]]);
	const target = document.createElement('div');
	document.body.append(target);
	flushSync(() => { mounted.push(mount(Comparator, { target, props: { get league() { return props.get('league')!; }, labMode } })); });
	return { root: target, setLeague: (next: string) => flushSync(() => { props.set('league', next); }) };
}
async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 0));
	await tick();
	flushSync();
}
async function selectGem(root: Element) {
	const input = root.querySelector<HTMLInputElement>('input.search-input')!;
	input.value = 'Kinetic';
	input.dispatchEvent(new Event('input', { bubbles: true }));
	await new Promise((resolve) => setTimeout(resolve, 130));
	await settle();
	const suggestion = root.querySelector('.dropdown-item');
	expect(suggestion).not.toBeNull();
	suggestion!.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
	await settle();
	await vi.waitFor(() => expect(root.querySelector('.trade-section')).not.toBeNull());
}
const selectedChip = (root: Element) => root.textContent?.includes('No trade data available') || root.querySelector('.trade-data') !== null;
const tradePrice = (root: Element) => root.querySelector('.trade-data .trade-floor-price')?.textContent ?? null;

afterEach(async () => {
	for (const component of mounted.splice(0)) await unmount(component);
	document.body.replaceChildren();
	localStorage.clear();
	vi.unstubAllGlobals();
	lookups = [];
});

describe('Comparator league fence', () => {
	it('clears the selected gem when the league prop changes', async () => {
		serve();
		lookups.push(Promise.resolve(cacheMiss()));
		const { root, setLeague } = attach('A');
		await selectGem(root);
		setLeague('B');
		await settle();
		expect(selectedChip(root)).toBe(false);
	});

	it('keeps the selected gem when the league prop is set to the same league', async () => {
		serve();
		lookups.push(Promise.resolve(cacheMiss()));
		const { root, setLeague } = attach('A');
		await selectGem(root);
		setLeague('A');
		await settle();
		expect(selectedChip(root)).toBe(true);
	});

	describe('cache-only lookup', () => {
		it('keep:happy Dedication market lookup renders the cached corrupted price at 21/20', async () => {
			serve((request) => {
				const body = JSON.parse(String(request?.body));
				if (body.gem !== name || body.variant !== '21/20c' || body.cacheOnly !== true) return cacheMiss();
				const fetchedAt = new Date().toISOString();
				return Response.json({
					gem: name, variant: '21/20c', league: 'A', total: 1, priceFloor: 137, priceCeiling: 137,
					priceSpread: 0, medianTop10: 137, medianTop3: 137, divinePrice: 200, tradeUrl: '', fetchedAt,
					signals: {}, listings: [{ price: 137, currency: 'chaos', chaosPrice: 137, indexedAt: fetchedAt,
						gemLevel: 21, gemQuality: 20, corrupted: true }]
				});
			}, { ...compareRow, variant: '21/20c' });
			const { root } = attach('A', 'dedication');
			const picker = root.querySelector<HTMLSelectElement>('.variant-select select')!;
			picker.value = '21/20';
			picker.dispatchEvent(new Event('change', { bubbles: true }));
			await settle();
			expect(picker.value).toBe('21/20');
			await selectGem(root);
			await vi.waitFor(() => expect(tradePrice(root)).toBe('137c'));
			expect(picker.value).toBe('21/20');
		});

		it('renders the trade price of a current-league result', async () => {
			serve();
			lookups.push(Promise.resolve(tradeHit('A')));
			const { root } = attach('A');
			await selectGem(root);
			await vi.waitFor(() => expect(tradePrice(root)).toBe('123c'));
		});

		it('renders no trade price for a foreign-league result', async () => {
			serve();
			lookups.push(Promise.resolve(tradeHit('B')));
			const { root } = attach('A');
			await selectGem(root);
			await settle();
			expect(tradePrice(root)).toBeNull();
			expect(root.textContent).toContain('No trade data available');
		});

		it('renders no trade price on a 204 cache miss without throwing', async () => {
			serve();
			const warn = vi.spyOn(console, 'warn');
			lookups.push(Promise.resolve(cacheMiss()));
			const { root } = attach('A');
			await selectGem(root);
			await settle();
			expect(tradePrice(root)).toBeNull();
			expect(root.textContent).toContain('No trade data available');
			expect(warn).not.toHaveBeenCalled();
		});
	});

	describe('pending cache-only lookup across a league rollover', () => {
		it.each(['A', 'B'])('drops the old league-A lookup answering with a %s payload after the gem is re-selected in B', async (payloadLeague) => {
			serve();
			const resolveOld = pending();
			lookups.push(Promise.resolve(cacheMiss()));
			const { root, setLeague } = attach('A');
			await selectGem(root);
			setLeague('B');
			await settle();
			await selectGem(root);
			resolveOld(tradeHit(payloadLeague));
			await settle();
			await settle();
			expect(tradePrice(root)).toBeNull();
			expect(root.textContent).toContain('No trade data available');
		});
	});

	// keep:critical
	it('offers exactly the four normal variants and restores them after a Dedication round trip', async () => {
		serve();
		const props = new SvelteMap<string, string>([['labMode', 'normal']]);
		const root = document.createElement('div');
		document.body.append(root);
		flushSync(() => {
			mounted.push(mount(Comparator, { target: root, props: {
				league: 'A',
				get labMode() { return props.get('labMode') as 'normal' | 'dedication'; }
			} }));
		});
		await settle();
		const picker = () => root.querySelector<HTMLSelectElement>('.variant-select select')!;
		const options = () => Array.from(picker().options, (o) => o.value);
		const normal = ['1/0', '1/20', '20/0', '20/20'];
		expect(options()).toEqual(normal);

		flushSync(() => { props.set('labMode', 'dedication'); });
		await settle();
		expect(options()).toEqual(['21/20', '21/23']);
		flushSync(() => { props.set('labMode', 'normal'); });
		await settle();
		expect(options()).toEqual(normal);
		expect(normal).toContain(picker().value);
	});
});

import wi9ComparatorSource from './Comparator.svelte?raw';

it.each(
[
	{ tag: 'keep:critical', tier: 'UNRATED', color: 'var(--color-lab-yellow)' },
	{ tag: 'keep:happy', tier: 'MID-HIGH', color: 'rgb(192, 132, 252)' },
	{ tag: 'keep:happy', tier: 'TOP', color: 'rgb(251, 191, 36)' },
	{ tag: 'keep:happy', tier: 'FLOOR', color: 'rgb(71, 85, 105)' },
	{ tag: 'keep:happy', tier: 'CHAOTIC', color: 'rgb(248, 113, 113)' }
])('$tag WI-9 Comparator: selected $tier preserves its badge instead of a silent LOW valuation', async ({ tier, color }) => {
	vi.stubGlobal('fetch', vi.fn(async (input: string | URL | Request) => {
		const url = new URL(String(input), window.location.origin);
		if (url.pathname.endsWith('/gems/names')) return Response.json({ names: [name] });
		if (url.pathname.endsWith('/compare')) return Response.json({ data: [{ ...compareRow, priceTier: tier }] });
		if (url.pathname.endsWith('/trade/lookup')) return cacheMiss();
		if (url.pathname.includes('history')) return Response.json({ data: [] });
		throw new Error('Unexpected request ' + url.pathname);
	}));
	const { root } = attach('Probe League');
	await selectGem(root);

		const badge = root.querySelector<HTMLElement>('.compare-card .tier-badge')!;
		expect(badge?.textContent).toBe(tier);
		expect(badge?.classList.contains('tier-' + tier.toLowerCase())).toBe(true);
		expect(badge?.classList.contains('tier-low')).toBe(false);
		const style = document.createElement('style');
		style.textContent = ':root { --color-lab-yellow: #eab308; }' + (wi9ComparatorSource.match(/<style[^>]*>([\s\S]*?)<\/style>/)?.[1] ?? '');
		document.head.append(style);
		try {
			expect(getComputedStyle(badge).color).toBe(color);
			if (tier === 'UNRATED') {
				const css = getComputedStyle(badge);
				expect(css.backgroundColor).toMatch(/^(transparent|rgba\(0, 0, 0, 0\))$/);
				expect(css.borderTopWidth).toBe('1px');
				expect(css.borderTopStyle).toBe('solid');
				expect(css.borderTopColor).toBe('rgba(234, 179, 8, 0.6)');
				expect(css.padding).toBe('1px 7px');
			}
			if (tier === 'CHAOTIC') expect(getComputedStyle(badge).backgroundColor).toBe('rgba(248, 113, 113, 0.15)');
		} finally { style.remove(); }

});
