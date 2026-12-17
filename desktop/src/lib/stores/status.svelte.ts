/**
 * Shared app status store — event-driven, no polling.
 *
 * Rust backend emits "status-changed" and "logs-changed" events on every
 * state mutation. The frontend subscribes once on app boot.
 *
 * Usage:
 *   import { store, initStatusStore } from '$lib/stores/status.svelte';
 *   // Read: store.status, store.logs
 *   // Call initStatusStore() once from root layout
 */
import { invoke } from '@tauri-apps/api/core';
import { listen } from '@tauri-apps/api/event';
import { loadEntitlements, refreshEntitlements, resetEntitlements } from '$lib/stores/entitlements.svelte';
import { checkForUpdate } from '$lib/updater/check';
import { onServerUrlChange } from '$lib/stores/server-base.svelte';

/** Shape of the Rust AppStatus struct emitted via "status-changed" events. */
export interface AppStatus {
	state: string;
	app_version: string;
	pair_code: string;
	detected_gems: string[];
	client_txt_path: string;
	client_txt_exists: boolean;
	server_url: string;
	sidebar_open: boolean;
	game_focused: boolean;
	trade_stale_warn_secs: number;
	trade_stale_critical_secs: number;
	trade_auto_refresh_secs: number;
	auto_trade_enabled: boolean;
	/** Hardware device fingerprint — hex SHA-256 (64 chars) for hardware, UUID for fallback. */
	device_id: string;
	/** True when this build hashed the id with the fixed dev salt rather than
	 *  the CI secret: it is then a DIFFERENT device on the server than a release
	 *  build on the same PC (docs/DEV-SETUP.md, "Build-time variables"). */
	device_id_dev_salt: boolean;
	/** Rounds accumulated in the pending font session — 0 when nothing is captured.
	 *  The session is stamped with the selected market at send time, so a non-zero
	 *  count is what makes a discardable pending run visible. */
	font_session_rounds: number;
	/** Set when the OCR engine could not resolve to en-US and fell back to the
	 *  Windows profile language — every read (gems, font options, merc rows) is
	 *  unreliable until the English (US) OCR pack is installed. Null when the
	 *  recognizer is fine or no scan has resolved one yet. */
	ocr_language_warning: string | null;
	/** Why every request is blocked this run (an unusable saved proxy, POE-360);
	 *  null with a usable proxy or none. */
	proxy_error: string | null;
}

/** Reactive store — mutate properties, never reassign the export. */
export const store = $state({
	/** Full app status from Rust AppState. */
	status: null as AppStatus | null,
	/** Log entries from Rust. */
	logs: [] as string[],
	/** Whether the Mercure SSE connection to the server is alive. */
	serverConnected: false,
	/** Update available — set by periodic check. */
	updateAvailable: false,
	/** Version string of the available update. */
	updateVersion: '',
});

const statusReadyListeners = new Set<() => void>();

/** Write a status and fire the onStatusReady listeners on the first non-null one. */
function setStatus(status: AppStatus | null) {
	store.status = status;
	if (!status) return;
	const ready = [...statusReadyListeners];
	statusReadyListeners.clear();
	for (const fn of ready) fn();
}

/**
 * Call `fn` once, when `store.status` is first non-null — immediately if it
 * already is. Non-reactive, so it also runs where effects do not (tests).
 * Returns the unsubscribe; unsubscribing before readiness cancels the call.
 */
export function onStatusReady(fn: () => void): () => void {
	if (store.status) { fn(); return () => {}; }
	statusReadyListeners.add(fn);
	return () => { statusReadyListeners.delete(fn); };
}

/**
 * Initialize the status store — loads initial state, subscribes to events.
 * Call once from the root (app) layout.
 * Returns a cleanup function to unsubscribe.
 */
export async function initStatusStore(): Promise<() => void> {
	// Subscribe to backend events first (so we don't miss any)
	const unlistenStatus = await listen<AppStatus>('status-changed', (event) => {
		setStatus(event.payload);
	});
	const unlistenServer = onServerUrlChange(noteServerUrl);

	const unlistenLogs = await listen('logs-changed', (event) => {
		store.logs = event.payload as string[];
	});

	// Then do initial load as fallback
	try {
		setStatus(await invoke<AppStatus>('get_status'));
	} catch (e) {
		console.warn('[store] initial get_status failed:', e);
	}
	try {
		store.logs = await invoke('get_logs') as string[];
	} catch (e) {
		console.warn('[store] initial get_logs failed:', e);
	}

	// Entitlements + update check on startup and every 30 minutes. FIRED, not
	// awaited: `loadEntitlements()` retries against an unreachable server for
	// as long as the app runs, so awaiting it here would hold the interval's
	// registration — and this function's cleanup handle — behind a network
	// that may never come up. The interval is armed unconditionally; only the
	// check inside waits for entitlements, and only up to a bound.
	void refreshEntitlementsThenCheck();
	const updateInterval = setInterval(refreshEntitlementsThenCheck, 30 * 60 * 1000);

	return () => {
		unlistenStatus();
		unlistenServer();
		unlistenLogs();
		clearInterval(updateInterval);
	};
}

/**
 * React to the saved server (the SSOT snapshot's `server` slice, POE-383).
 * `previous` is null for the first url this store hears.
 *
 * A CHANGE means the grant on screen — hidden modules and update channel — came
 * from a server the app is no longer talking to: the local server and
 * production hold different roles for the same device. So a change withdraws
 * the grant and asks the new server at once, instead of drawing the previous
 * server's answers until the 30-minute tick, a restart, or an exchange update.
 * The divine rate is synced on the first status and on a change; its store
 * withdraws a rate another server answered before it asks. The first url
 * is the saved server becoming known. Startup asks for the grant on its own.
 * A repeated url never reaches here (`onServerUrlChange`).
 */
function noteServerUrl(_url: string, previous: string | null): void {
	if (previous !== null) {
		resetEntitlements();
		void refreshEntitlements();
	}
	// Native ESM overlay entry at api.ts otherwise reads VARIANTS before initialization through SSOT.
	void import('$lib/stores/divine-rate.svelte')
		.then(({ syncDivineRateToServer }) => syncDivineRateToServer())
		.catch((e) => console.warn('[store] divine-rate server sync failed:', e));
}

/**
 * How long a check waits for `/api/device/me` before it runs anyway.
 *
 * The channel decides WHICH manifests get asked, so a check that runs before
 * entitlements land asks the stable one alone — hence a wait. The wait is
 * bounded because `loadEntitlements()` keeps retrying an unreachable server
 * for the life of the app, and a check that waited on that would never run.
 */
const ENTITLEMENTS_FIRST_CHECK_WAIT_MS = 10_000;

function sleep(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * Refresh entitlements, then check for updates — waiting at most
 * `ENTITLEMENTS_FIRST_CHECK_WAIT_MS` for the refresh.
 *
 * Used for the startup check AND the 30-minute tick, so a device promoted on
 * the server picks its channel and features up without a restart (POE-203).
 * Never rejects: both halves swallow their own failures.
 */
async function refreshEntitlementsThenCheck(): Promise<void> {
	await Promise.race([loadEntitlements(), sleep(ENTITLEMENTS_FIRST_CHECK_WAIT_MS)]);
	await checkForUpdates();
}

type UpdateCheckResult = { kind: 'offered'; version: string } | { kind: 'none' } | { kind: 'failed' };

let updateOfferGeneration = 0;

function setUpdateOffer(version: string | null): void {
	store.updateAvailable = version !== null;
	store.updateVersion = version ?? '';
}

export function invalidateUpdateOffer(): void {
	updateOfferGeneration++;
	setUpdateOffer(null);
}

/**
 * Silently check for app updates and update the store.
 *
 * Channel-aware through `checkForUpdate` — a beta device is offered whichever
 * of the two manifests is higher. Only the version is kept here, so the offer
 * itself is released; Settings re-checks before it installs anything.
 */
export async function checkForUpdates(): Promise<UpdateCheckResult> {
	const startedIn = updateOfferGeneration;
	try {
		const update = await checkForUpdate();
		const version = update?.version ?? null;
		if (startedIn === updateOfferGeneration) setUpdateOffer(version);
		if (update) {
			await update.close().catch(e => console.warn('[updater] could not release the offer:', e));
		}
		return version === null || startedIn !== updateOfferGeneration
			? { kind: 'none' }
			: { kind: 'offered', version };
	} catch (e) {
		console.warn('[updater] check failed:', e);
		return { kind: 'failed' };
	}
}
