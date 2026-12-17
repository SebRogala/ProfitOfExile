// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { invoke } from '@tauri-apps/api/core';
import Comparator from './Comparator.svelte';
import wi9ComparatorSource from './Comparator.svelte?raw';
import { mapCompareRow } from '$lib/api';
import { defaultSelectedGem } from '$lib/comparator-selection';
import { applySnapshot } from '$lib/stores/ssot.svelte';
import { applyServerSlice, resetServerBaseForTests } from '$lib/stores/server-base.svelte';
import type { TradeLookupResult } from '$lib/tradeApi';

vi.mock('@tauri-apps/api/core', () => ({ invoke: vi.fn(async () => null) }));
vi.mock('@tauri-apps/api/event', () => ({ listen: vi.fn(async () => () => {}) }));

const mounted: ReturnType<typeof mount>[] = [];
const name = 'Ice Nova of Frostbolts';
const compareRow = {
	name, variant: '20/20', color: 'BLUE', confidence: 'OK', roi: 31, roiPercent: 282,
	weightedRoi: 28, signal: 'STABLE', cv: 0, windowSignal: 'HOLD', advancedSignal: '',
	liquidityTier: 'MED', transListings: 9, transVelocity: 0, baseListings: 20,
	baseVelocity: 0, basePrice: 11, transPrice: 42, sparkline: [], sparklineListings: [],
	signalHistory: [], lowConfidence: false, tierAction: '', sellUrgency: '',
	sellReason: '', sellability: 48, sellabilityLabel: 'MODERATE', low7d: 38, high7d: 45, histPosition: 0,
	sellConfidence: 'FAIR', tradeConfidenceNote: '', gcpRecipeCost: 0, gcpRecipeBase: 0,
	gcpRecipeSaves: 0, baseName: 'Ice Nova', recommendation: 'OK', transfiguredName: name
};

function serveCompare(row: typeof compareRow & { priceTier?: string }) {
	vi.stubGlobal('fetch', vi.fn(async (input: string | URL | Request) => {
		const url = new URL(String(input));
		if (url.pathname.endsWith('/gems/names')) return Response.json({ names: [name] });
		if (url.pathname.endsWith('/compare')) return Response.json({ data: [row] });
		if (url.pathname.includes('history')) return Response.json({ data: [] });
		throw new Error('Unexpected request ' + url.pathname);
	}));
}

async function selectGem(root: Element) {
	const input = root.querySelector<HTMLInputElement>('input.search-input')!;
	input.value = 'Ice Nova';
	input.dispatchEvent(new Event('input', { bubbles: true }));
	await vi.waitFor(() => { flushSync(); expect(root.querySelector('.dropdown-item')?.textContent).toContain(name); });
	root.querySelector('.dropdown-item')!.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
}

beforeEach(() => {
	applyServerSlice({ url: 'https://server.test', defaultUrl: 'https://server.test' });
	applySnapshot({ league: { name: 'Probe League' }, normalVariant: '20/20', dedicationVariant: '21/23' });
});
afterEach(async () => {
	for (const component of mounted.splice(0)) await unmount(component);
	document.body.replaceChildren();
	vi.unstubAllGlobals();
	vi.mocked(invoke).mockReset();
	resetServerBaseForTests();
});

type CompareResponseRow = {
	transfiguredName: string;
	transfiguredPrice: number;
	variant: string;
	signal?: string;
	trade?: TradeLookupResult;
};

async function showCompareRows(rows: CompareResponseRow[]) {
	vi.stubGlobal('fetch', vi.fn(async (input: string | URL | Request) => {
		const url = new URL(String(input));
		if (url.pathname.endsWith('/gems/names')) {
			return Response.json({ names: rows.map((row) => row.transfiguredName) });
		}
		if (url.pathname.endsWith('/compare')) {
			const gems = url.searchParams.get('gems')?.split(',') ?? [];
			const data = rows.filter((row) => gems.includes(row.transfiguredName));
			return Response.json({ data });
		}
		if (url.pathname.includes('history')) return Response.json({ data: [] });
		throw new Error('Unexpected request ' + url.pathname);
	}));
	const root = document.body.appendChild(document.createElement('div'));
	flushSync(() => mounted.push(mount(Comparator, { target: root })));
	const input = root.querySelector<HTMLInputElement>('input.search-input')!;
	for (const { transfiguredName } of rows) {
		input.value = transfiguredName;
		input.dispatchEvent(new Event('input', { bubbles: true }));
		await vi.waitFor(() => {
			flushSync();
			expect(root.querySelector('.dropdown-item')?.textContent).toContain(transfiguredName);
		});
		root.querySelector('.dropdown-item')!.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
	}
	await vi.waitFor(() => {
		flushSync();
		expect(root.querySelectorAll('.compare-card')).toHaveLength(rows.length);
	});
	return root;
}

it('keep:regression selects the 42c gem when the 359c gem has a 14c trade floor', async () => {
	const dearGem = 'Ice Nova of Frostbolts';
	const rival = 'Ice Nova of Deep Freeze';
	const fetchedAt = new Date().toISOString();
	const root = await showCompareRows([
		{
			transfiguredName: dearGem,
			transfiguredPrice: 359,
			variant: '20/20',
			trade: {
				gem: dearGem, variant: '20/20', league: 'Probe League', total: 1,
				priceFloor: 14, priceCeiling: 14, priceSpread: 0, medianTop10: 14, medianTop3: 14,
				listings: [{
					price: 14, currency: 'chaos', chaosPrice: 14, indexedAt: fetchedAt,
					gemLevel: 20, gemQuality: 20, corrupted: false
				}],
				signals: { sellerConcentration: 'THIN', cheapestStaleness: 'FRESH', priceOutlier: false, uniqueAccounts: 1 },
				divinePrice: 0, tradeUrl: '', fetchedAt
			}
		},
		{ transfiguredName: rival, transfiguredPrice: 42, variant: '20/20' }
	]);

	expect(root.querySelector('.trade-floor-price')?.textContent).toBe('14c');
	expect(root.querySelector('.compare-card.queue-selected .card-name')?.textContent).toBe(rival);
});

it('keep:critical matches the overlay pick when a dumping signal could silently change the queued gem', async () => {
	const rows = [
		{ transfiguredName: 'Ice Nova of Frostbolts', transfiguredPrice: 100, variant: '20/20', signal: 'DUMPING' },
		{ transfiguredName: 'Ice Nova of Deep Freeze', transfiguredPrice: 95, variant: '20/20' }
	];
	const root = await showCompareRows(rows);

	expect(root.querySelector('.compare-card.queue-selected .card-name')?.textContent)
		.toBe(defaultSelectedGem(rows.map(mapCompareRow), null, {}));
});

it('keep:happy Dedication market lookup renders the native corrupted price at 21/20', async () => {
	serveCompare({ ...compareRow, variant: '21/20c', priceTier: 'TOP' });
	const fetchedAt = new Date().toISOString();
	const result = {
		gem: name, variant: '21/20c', league: 'Probe League', total: 1,
		priceFloor: 137, priceCeiling: 137, priceSpread: 0, medianTop10: 137, medianTop3: 137,
		listings: [{ price: 137, currency: 'chaos', chaosPrice: 137, indexedAt: fetchedAt, gemLevel: 21, gemQuality: 20, corrupted: true }],
		divinePrice: 0, tradeUrl: '', fetchedAt,
		signals: { sellerConcentration: 'NORMAL', cheapestStaleness: 'FRESH', priceOutlier: false, uniqueAccounts: 1 }
	};
	vi.mocked(invoke).mockImplementation(async (command, args) => {
		if (command !== 'trade_lookup') return null;
		return args && 'variant' in args && args.variant === '21/20c'
			? result
			: { ...result, variant: '21/20', total: 0, listings: [] };
	});

	const root = document.body.appendChild(document.createElement('div'));
	flushSync(() => mounted.push(mount(Comparator, { target: root, props: { labMode: 'dedication' } })));
	const selection = () => root.querySelector('.variant-select button[aria-pressed="true"]')?.textContent?.trim();
	const option = Array.from(root.querySelectorAll<HTMLButtonElement>('.variant-select button'))
		.find((button) => button.textContent?.trim() === '21/20');
	expect(option).toBeDefined();
	flushSync(() => option!.click());
	expect(selection()).toBe('21/20');
	await selectGem(root);
	await vi.waitFor(() => { flushSync(); expect(root.querySelector('.trade-fetch-btn')).not.toBeNull(); });
	root.querySelector<HTMLButtonElement>('.trade-fetch-btn')!.click();

	await vi.waitFor(() => { flushSync(); expect(root.querySelector('.trade-floor-price')?.textContent).toBe('137c'); });
	expect(invoke).toHaveBeenCalledWith('trade_lookup', {
		gem: name, variant: '21/20c', divineRate: undefined, mode: 'dedication'
	});
	expect(selection()).toBe('21/20');
});

it.each(
[
	{ tag: 'keep:critical', tier: 'UNRATED', color: '#eab308' },
	{ tag: 'keep:happy', tier: 'MID-HIGH', color: '#c084fc' },
	{ tag: 'keep:happy', tier: 'TOP', color: '#fbbf24' },
	{ tag: 'keep:happy', tier: 'FLOOR', color: '#475569' },
	{ tag: 'keep:happy', tier: 'CHAOTIC', color: '#f87171' }
])('$tag WI-9 Comparator: selected $tier preserves its badge instead of a silent LOW valuation', async ({ tier, color }) => {
	serveCompare({ ...compareRow, priceTier: tier });
	const root = document.body.appendChild(document.createElement('div'));
	flushSync(() => mounted.push(mount(Comparator, { target: root })));
	await selectGem(root);
	await vi.waitFor(() => { flushSync(); expect(root.querySelector('.compare-card .tier-badge')?.textContent).toBe(tier); });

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

