// @vitest-environment happy-dom
import { flushSync, mount, unmount } from 'svelte';
import { expect, it } from 'vitest';
import apiSource from '$lib/api.ts?raw';
import MarketOverview from './MarketOverview.svelte';
import overviewSource from './MarketOverview.svelte?raw';

it('keep:regression renders overview averages without deltas', async () => {
	const data = {
		avgTransPrice: 42,
		avgTransPriceDelta: 3,
		avgBaseListings: 17,
		avgBaseListingsDelta: -2,
		activeGems: 1,
		mostVolatileColor: 'RED',
		mostVolatileCV: 0,
		mostStableColor: 'RED',
		mostStableCV: 0,
		temporalMode: 'none',
		divineRate: 0,
		sellConfidenceSpread: {},
		signalDistribution: {},
		offerings: []
	};

	const target = document.createElement('div');
	const overview = mount(MarketOverview, { target, props: { data } });
	try {
		flushSync();
		const labels = Array.from(target.querySelectorAll('.stat-label'));
		const valueFor = (label: string) =>
			labels.find((element) => element.textContent?.trim() === label)
				?.nextElementSibling?.textContent?.trim();

		expect.soft(valueFor('Market avg price (transfigured):')).toMatch(/^42c(?:\s*\(\+3\)\/12h)?$/);
		expect.soft(valueFor('Market avg base listings:')).toMatch(/^17(?:\s*\(-2\)\/12h)?$/);
		expect.soft(target.textContent).not.toContain('/12h');

		for (const key of ['avgTransPriceDelta', 'avgBaseListingsDelta']) {
			expect.soft(apiSource.includes(key), `api.ts contains ${key}`).toBe(false);
			expect.soft(overviewSource.includes(key), `MarketOverview.svelte contains ${key}`).toBe(false);
		}
	} finally {
		await unmount(overview);
	}
});
