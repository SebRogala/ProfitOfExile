/**
 * The overlay route's heartbeat for Rust's `overlay_health` check.
 *
 * Every `HEARTBEAT_INTERVAL_MS` it asks for ONE animation frame and reports
 * whether it fired within `RAF_PROBE_TIMEOUT_MS`, with the age of the window's
 * last successful `get_ssot`. One frame per interval, not a running rAF loop:
 * a loop would make every transparent monitor-sized overlay render
 * continuously. Rust judges a probe only when the window was visible for its
 * whole length, because a hidden window may run no frames.
 */

export const HEARTBEAT_INTERVAL_MS = 10_000;
/** Mirrors `RAF_PROBE_TIMEOUT` in `src-tauri/src/overlay_health.rs`. */
export const RAF_PROBE_TIMEOUT_MS = 2_000;

export interface HeartbeatPorts {
	requestFrame(callback: () => void): void;
	setTimeout(callback: () => void, ms: number): unknown;
	setInterval(callback: () => void, ms: number): unknown;
	clearInterval(handle: unknown): void;
	ssotAgeMs(): number | null;
	send(beat: { rafOk: boolean; ssotAgeMs: number | null }): Promise<unknown>;
	warn(msg: string, e: unknown): void;
}

/** Start the heartbeat; returns its cleanup. */
export function startOverlayHeartbeat(ports: HeartbeatPorts): () => void {
	let stopped = false;
	function probe(): void {
		let settled = false;
		const report = (rafOk: boolean) => {
			if (settled || stopped) return;
			settled = true;
			ports.send({ rafOk, ssotAgeMs: ports.ssotAgeMs() }).catch((e) => ports.warn('[overlay] heartbeat failed:', e));
		};
		ports.requestFrame(() => report(true));
		ports.setTimeout(() => report(false), RAF_PROBE_TIMEOUT_MS);
	}
	probe();
	const timer = ports.setInterval(probe, HEARTBEAT_INTERVAL_MS);
	return () => {
		stopped = true;
		ports.clearInterval(timer);
	};
}
