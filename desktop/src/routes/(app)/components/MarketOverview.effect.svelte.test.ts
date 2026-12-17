// @vitest-environment happy-dom
import { flushSync, mount, unmount } from 'svelte';
import { expect, it, vi } from 'vitest';
import type { MarketOverviewData } from '$lib/api';
import apiSource from '$lib/api.ts?raw';
import MarketOverview from './MarketOverview.svelte';
import overviewSource from './MarketOverview.svelte?raw';

const overviewData: MarketOverviewData = {
	avgTransPrice: 42,
	avgBaseListings: 17,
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

it('keep:regression renders overview averages without deltas', async () => {
	const data = { ...overviewData, avgTransPriceDelta: 3, avgBaseListingsDelta: -2 };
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

it('keep:regression renders offering hours in local time', async ({ onTestFinished }) => {
	vi.stubEnv('TZ', 'Europe/Warsaw');
	vi.useFakeTimers({ toFake: ['Date'] });
	onTestFinished(() => {
		vi.useRealTimers();
		vi.unstubAllEnvs();
	});
	vi.setSystemTime(new Date('2026-01-15T12:00:00Z'));

	const data: MarketOverviewData = {
		...overviewData,
		offerings: [{
			name: 'Test offering',
			fragmentId: 'test-offering',
			currentPrice: 10,
			cheapHours: [{ hour: 13, median: 8 }],
			expensiveHours: [{ hour: 16, median: 12 }],
			cheapDays: [],
			expensiveDays: [],
			hourlyMedians: [],
			todayHourMedians: [],
			sparkline: []
		}]
	};

	const target = document.createElement('div');
	const overview = mount(MarketOverview, { target, props: { data } });
	try {
		flushSync();
		const hours = (selector: string) =>
			Array.from(target.querySelectorAll(selector), (element) =>
				element.textContent?.trim().split(/\s+/)[0]
			);

		expect.soft(hours('.off-timer-at'), 'offering timers').toEqual(['14:00', '17:00']);
		expect.soft(hours('.off-hour'), 'cheap and expensive hours').toEqual(['14:00', '17:00']);
	} finally {
		await unmount(overview);
	}
});
