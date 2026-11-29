import { describe, expect, it } from 'vitest';
import { RAF_PROBE_TIMEOUT_MS, startOverlayHeartbeat } from './overlay-heartbeat';

/** Manual clock: frames and timers fire only when the test says so. */
function harness() {
	const frames: (() => void)[] = [];
	const timeouts: { at: number; run: () => void }[] = [];
	const sent: { rafOk: boolean; ssotAgeMs: number | null }[] = [];
	let now = 0;
	const stop = startOverlayHeartbeat({
		requestFrame: (callback) => { frames.push(callback); },
		setTimeout: (callback, ms) => timeouts.push({ at: now + ms, run: callback }),
		setInterval: () => 1,
		clearInterval: () => {},
		ssotAgeMs: () => 1500,
		send: async (beat) => { sent.push(beat); },
		warn: () => {}
	});
	return {
		sent,
		stop,
		frame: () => frames.shift()?.(),
		advance(ms: number) {
			now += ms;
			for (const t of timeouts.filter((t) => t.at <= now)) t.run();
		}
	};
}

describe('overlay heartbeat probe', () => {
	// keep:critical — silent: a probe that misreports hides a window that stopped painting from overlay_health.
	it('reports each probe exactly once, by whichever of frame and timeout comes first', () => {
		const cases: { name: string; act: (h: ReturnType<typeof harness>) => void; expected: boolean[] }[] = [
			{ name: 'frame fires', act: (h) => { h.frame(); h.advance(RAF_PROBE_TIMEOUT_MS); }, expected: [true] },
			{ name: 'no frame', act: (h) => h.advance(RAF_PROBE_TIMEOUT_MS), expected: [false] },
			{ name: 'frame after the timeout', act: (h) => { h.advance(RAF_PROBE_TIMEOUT_MS); h.frame(); }, expected: [false] }
		];
		for (const c of cases) {
			const h = harness();
			c.act(h);
			expect(h.sent.map((b) => b.rafOk), c.name).toEqual(c.expected);
			expect(h.sent.map((b) => b.ssotAgeMs), c.name).toEqual(c.expected.map(() => 1500));
		}
	});
});
