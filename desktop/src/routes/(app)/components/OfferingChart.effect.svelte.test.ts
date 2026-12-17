// @vitest-environment happy-dom
import { flushSync, mount, unmount } from 'svelte';
import { expect, it, vi } from 'vitest';
import OfferingChart from './OfferingChart.svelte';

it('keep:regression starts the offering chart at the first whole local hour', async ({ onTestFinished }) => {
	vi.stubEnv('TZ', 'Europe/Warsaw');
	onTestFinished(() => {
		vi.unstubAllEnvs();
	});
	if (typeof ResizeObserver === 'undefined') {
		vi.stubGlobal('ResizeObserver', class {
			observe() {}
			disconnect() {}
		});
		onTestFinished(() => {
			vi.unstubAllGlobals();
		});
	}

	const data = [
		{ time: '2026-01-15T13:00:00Z', price: 8 },
		{ time: '2026-01-15T19:00:00Z', price: 12 }
	];
	const target = document.createElement('div');
	const chart = mount(OfferingChart, { target, props: { data } });
	try {
		flushSync();
		const labels = Array.from(target.querySelectorAll('svg text[text-anchor="middle"]'));
		const firstTick = labels.find((label) => label.textContent !== 'now');

		expect(firstTick?.textContent).toBe('14:00');
	} finally {
		await unmount(chart);
	}
});
