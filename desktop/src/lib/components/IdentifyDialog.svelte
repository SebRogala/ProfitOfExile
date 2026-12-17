<script lang="ts">
	import { setDeviceBeta } from '$lib/api';
	import { checkForUpdates, invalidateUpdateOffer, store } from '$lib/stores/status.svelte';
	import { getServerUrl } from '$lib/stores/server-base.svelte';
	import {
		applySelfSetRole, entitlements, getEntitlementsResetGeneration, markRegistered,
		refreshEntitlements, registration,
	} from '$lib/stores/entitlements.svelte';
	import {
		canCheckStableDowngrade, checkStableDowngrade, discardUpdateOffer, prereleaseBaseVersion,
	} from '$lib/updater/check';
	import { createSettingsUpdateController } from '$lib/updater/settings-update.svelte';
	import { getVersion } from '@tauri-apps/api/app';
	import { relaunch } from '@tauri-apps/plugin-process';
	import type { Update } from '@tauri-apps/plugin-updater';
	import Button from './Button.svelte';

	let { open = $bindable(false) } = $props();

	let alias = $state('');
	let shortId = $state('');
	let submitting = $state(false);
	let error = $state('');
	let success = $state('');
	let appVersion = $state('');
	let betaBusy = $state<'enable' | 'disable' | null>(null);
	let betaMessage = $state<{ text: string; error?: boolean } | null>(null);
	type StableUpdateController = ReturnType<typeof createSettingsUpdateController>;
	let displayStable = $state.raw<StableUpdateController | null>(null);
	let activeStable = $state.raw<StableUpdateController | null>(null);
	let stableRelaunchSettled = false;
	let betaRequestId = 0;
	const dialogId = $props.id();
	const betaHintId = `${dialogId}-beta-hints`;
	const stableHintId = `${dialogId}-stable-hints`;

	const registrationPending = $derived(registration.state === 'checking' || registration.state === 'unknown');
	const registeredRole = $derived(registration.state === 'registered' ? registration.role : '');
	const canToggleBeta = $derived(registeredRole === 'user' || registeredRole === 'beta');
	const needsAlias = $derived(registration.state === 'unregistered');
	const onBetaBuild = $derived(appVersion.includes('-beta.'));
	const releaseVersion = $derived(prereleaseBaseVersion(appVersion));
	const downgradeEligible = $derived(!!releaseVersion && canCheckStableDowngrade());
	const stableOffer = $derived(activeStable ?? (downgradeEligible ? displayStable : null));
	const installingStable = $derived(activeStable?.status === 'downloading');

	$effect(() => {
		if (open) {
			alias = '';
			error = '';
			success = '';
			submitting = false;
			shortId = store.status?.device_id?.slice(0, 8) ?? '??';
			// The tester opens this after being told about a promote. The store's
			// next scheduled ask may be half an hour out — so ask it to refresh.
			void refreshEntitlements();
		}
	});

	$effect(() => {
		if (!open) return;
		betaMessage = null;
		appVersion = '';
		let active = true;
		getVersion()
			.then(v => { if (active) appVersion = v; })
			.catch(() => {});
		return () => {
			active = false;
			betaRequestId++;
			if (activeStable?.status === 'error' || stableRelaunchSettled) {
				activeStable = null;
			}
		};
	});

	$effect(() => {
		displayStable = null;
		if (!open || !downgradeEligible || activeStable) return;

		let active = true;
		let displayOffer: Update | null = null;
		void checkStableDowngrade(appVersion).then((offer) => {
			if (!offer) return;
			if (!active || !open || !downgradeEligible || activeStable) {
				void discardUpdateOffer(offer);
				return;
			}
			displayOffer = offer;
			displayStable = stableInstallController(offer.version);
		}).catch(() => {});

		return () => {
			active = false;
			void discardUpdateOffer(displayOffer);
		};
	});

	function stableInstallController(version: string): StableUpdateController {
		return createSettingsUpdateController(
			{ updateAvailable: true, updateVersion: version },
			{ checkForUpdate: () => recheckStableDowngrade(version), relaunch }
		);
	}

	async function recheckStableDowngrade(version: string): Promise<Update> {
		const offer = await checkStableDowngrade();
		if (offer?.version === version) return offer;
		await discardUpdateOffer(offer);
		throw new Error('Stable build no longer offered');
	}

	async function installStable() {
		if (!stableOffer || !downgradeEligible || installingStable || betaBusy) return;
		const controller = stableOffer.status === 'error'
			? stableInstallController(stableOffer.version)
			: stableOffer;
		activeStable = controller;
		stableRelaunchSettled = false;
		await controller.installUpdate();
		// The controller stays in downloading after a successful relaunch.
		if (controller.status === 'downloading') stableRelaunchSettled = true;
	}

	async function toggleBeta() {
		if (betaBusy || installingStable || !canToggleBeta) return;

		const preRole = registeredRole;
		const enable = preRole === 'user';
		const resetGeneration = getEntitlementsResetGeneration();
		const requestId = ++betaRequestId;
		const canShowResult = () => open && requestId === betaRequestId
			&& resetGeneration === getEntitlementsResetGeneration();

		betaBusy = enable ? 'enable' : 'disable';
		betaMessage = null;
		const result = await setDeviceBeta(enable);
		betaBusy = null;
		if (resetGeneration !== getEntitlementsResetGeneration()) return;

		if (!result.ok) {
			if (canShowResult()) betaMessage = { text: betaError(result), error: true };
			if (result.status === 409 || result.status === 403) void refreshEntitlements();
			return;
		}

		const previousChannel = entitlements.channel;
		applySelfSetRole(result.body, preRole);
		if (previousChannel !== entitlements.channel) invalidateUpdateOffer();
		if (!enable) {
			if (canShowResult()) betaMessage = { text: 'Beta disabled.' };
			return;
		}

		const update = await checkForUpdates();
		if (!canShowResult()) return;
		switch (update.kind) {
			case 'offered':
				betaMessage = { text: `Beta enabled. Update v${update.version} is available in Settings.` };
				break;
			case 'none':
				betaMessage = { text: 'Beta enabled. No newer beta build yet.' };
				break;
			case 'failed':
				betaMessage = { text: 'Beta enabled. Update check failed; the app retries within 30 min.' };
				break;
		}
	}

	function betaError(result: { status: number; error: string; errorFromBody?: boolean }): string {
		switch (result.status) {
			case 0: return 'Server unreachable. Try again.';
			case 403: return 'This device can’t change its channel.';
			case 404: return 'This server doesn’t offer self-serve beta yet.';
			case 409: return 'This role is set by the operator; it can’t be changed here.';
			default: return result.errorFromBody ? result.error : `Server returned ${result.status}`;
		}
	}

	async function identify() {
		const trimmed = alias.trim();
		if (!trimmed) {
			error = 'Alias cannot be empty';
			return;
		}
		if (trimmed.length > 64) {
			error = 'Alias too long (max 64 characters)';
			return;
		}

		submitting = true;
		error = '';
		success = '';

		try {
			const serverUrl = getServerUrl();
			if (!serverUrl) {
				error = 'No server URL configured';
				return;
			}

			const deviceId = store.status?.device_id;
			const headers: Record<string, string> = { 'Content-Type': 'application/json' };
			if (deviceId && typeof deviceId === 'string') {
				headers['X-Device-ID'] = deviceId;
			}
			if (appVersion) {
				headers['X-App-Version'] = appVersion;
			}

			const resp = await fetch(`${serverUrl}/api/device/identify`, {
				method: 'POST',
				headers,
				body: JSON.stringify({ alias: trimmed }),
			});

			if (!resp.ok) {
				const body = await resp.json().catch(() => ({ error: resp.statusText }));
				error = body.error || `Server returned ${resp.status}`;
				return;
			}

			const body = await resp.json();
			success = `Identified as "${body.alias}"`;
			markRegistered(body.alias);

			// Auto-close after a short delay
			setTimeout(() => { open = false; }, 1500);
		} catch (e: any) {
			error = e.message || 'Failed to identify';
		} finally {
			submitting = false;
		}
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			open = false;
		} else if (e.key === 'Enter' && !submitting && e.target instanceof Element
			&& !e.target.closest('.beta button')) {
			identify();
		}
	}
</script>

{#if open}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="backdrop" onkeydown={handleKeydown} onclick={() => open = false}>
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="dialog" onclick={(e) => e.stopPropagation()}>
			<div class="header">
				<h3>Identify Device</h3>
				<button class="close-btn" onclick={() => open = false}>&times;</button>
			</div>

			<div class="body">
				<div class="device-info">
					<span class="label">Device</span>
					<code class="device-code">{shortId || '...'}</code>
				</div>
				{#if store.status?.device_id_dev_salt}
					<!-- A build without APP_FINGERPRINT_SECRET hashes with the dev salt, so
					     this id is a different device on the server than the release build
					     on the same PC — the one thing a hash alone can never tell you. -->
					<span class="hint">Dev-salt build: this is not the id a release build has on this PC (docs/DEV-SETUP.md, "Build-time variables").</span>
				{/if}

				<div class="registration" class:registered={registration.state === 'registered'}>
					{#if registration.state === 'checking'}
						Checking registration…
					{:else if registration.state === 'registered'}
						Registered as "{registration.alias}"{registration.role ? ` · role ${registration.role}` : ''}
					{:else if registration.state === 'unregistered'}
						Not registered on the server yet
					{:else}
						Server unreachable — registration unknown
					{/if}
				</div>

				<div class="beta">
					<div class="beta-row">
						<span class="label">Channel</span>
						<span class="channel">{registrationPending ? '—' : entitlements.channel}</span>
						{#if canToggleBeta || needsAlias}
							<Button
								type="button"
								disabled={needsAlias || betaBusy !== null || installingStable}
								title={needsAlias ? 'Not registered' : undefined}
								aria-busy={betaBusy !== null ? 'true' : undefined}
								aria-describedby={betaHintId}
								onclick={toggleBeta}
							>
								{betaBusy === 'enable' ? 'Enabling…' : betaBusy === 'disable' ? 'Disabling…' : registeredRole === 'beta' ? 'Disable beta' : 'Enable beta'}
							</Button>
						{:else if registeredRole === 'editor' || registeredRole === 'admin'}
							<span class="included">Beta included with role {registeredRole}</span>
						{:else if !registrationPending}
							<span class="included">Channel set by the operator.</span>
						{/if}
					</div>
					{#if canToggleBeta || needsAlias}
						<div id={betaHintId}>
							{#if stableOffer && downgradeEligible}
								<div class="hint">You are on beta build {appVersion}; stable {releaseVersion} replaces it when it ships.</div>
							{:else if registeredRole === 'user' && releaseVersion}
								<div class="hint">You are on a beta build; stable {releaseVersion} will replace it. To leave sooner, install stable by hand.</div>
							{/if}
							{#if needsAlias}
								<div class="hint">Register this device to join beta: set an alias below.</div>
							{:else if registeredRole === 'beta'}
								<div class="hint">
									Hides beta tools and stops beta updates.
									{#if onBetaBuild}This build stays until a newer stable ships; to leave sooner, install stable by hand.{/if}
								</div>
							{:else}
								<div class="hint warn">⚠ Beta builds may be unstable. Beta tools show at once, then the app checks for a beta update.</div>
							{/if}
						</div>
					{/if}
					{#if stableOffer}
						<div class="downgrade">
							<div class="beta-row">
								<span class="label">Latest stable</span>
								<span class="channel">v{stableOffer.version}</span>
								<Button
									type="button"
									disabled={installingStable || betaBusy !== null || !downgradeEligible}
									aria-busy={installingStable ? 'true' : undefined}
									aria-describedby={stableHintId}
									onclick={installStable}
								>
									{installingStable ? 'Installing…' : stableOffer.status === 'error' ? 'Retry' : 'Install stable'}
								</Button>
							</div>
							<div id={stableHintId}>
								{#if installingStable}
									<div class="hint" role="status">
										{stableOffer.progress > 0
											? `Downloading… (${Math.round(stableOffer.progress / 1024)}KB). The app restarts when done.`
											: 'Downloading…'}
									</div>
								{:else}
									{#if stableOffer.status === 'error'}
										<div class="hint err" role="alert">⚠ Install failed: {stableOffer.error}. You stay on this beta build.</div>
									{/if}
									<div class="hint">Optional downgrade: installs this older stable build, then the app restarts.</div>
									<div class="hint">Settings changed in the beta may be lost or reset to defaults.</div>
								{/if}
							</div>
						</div>
					{/if}
					{#if betaMessage}
						<div class="message" class:error={betaMessage.error} class:success={!betaMessage.error} role={betaMessage.error ? 'alert' : 'status'}>
							{betaMessage.text}
						</div>
					{/if}
				</div>

				<div class="field">
					<label for="identify-alias">Alias</label>
					<!-- svelte-ignore a11y_autofocus -->
					<input
						id="identify-alias"
						type="text"
						placeholder="e.g. Gaming PC, Laptop"
						bind:value={alias}
						maxlength="64"
						autofocus
						disabled={submitting}
					/>
					<span class="hint">A name for this device so the server can identify it.</span>
				</div>

				{#if error}
					<div class="message error">{error}</div>
				{/if}
				{#if success}
					<div class="message success">{success}</div>
				{/if}
			</div>

			<div class="footer">
				<button class="btn cancel" onclick={() => open = false} disabled={submitting}>Cancel</button>
				<button class="btn identify" onclick={identify} disabled={submitting || !alias.trim()}>
					{submitting ? 'Identifying...' : 'Identify'}
				</button>
			</div>
		</div>
	</div>
{/if}

<style>
	.backdrop {
		position: fixed;
		inset: 0;
		background: rgba(0, 0, 0, 0.6);
		display: flex;
		align-items: center;
		justify-content: center;
		z-index: 9999;
	}

	.dialog {
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: 8px;
		width: 380px;
		box-shadow: 0 8px 32px rgba(0, 0, 0, 0.4);
	}

	.header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 12px 16px;
		border-bottom: 1px solid var(--border);
	}

	.header h3 {
		font-size: 14px;
		font-weight: 600;
		color: var(--text);
	}

	.close-btn {
		background: none;
		border: none;
		color: var(--text-muted);
		font-size: 18px;
		cursor: pointer;
		padding: 0 4px;
		line-height: 1;
	}
	.close-btn:hover { color: var(--text); }

	.body {
		padding: 16px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.device-info {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.label {
		color: var(--text-muted);
		font-size: 12px;
	}

	.device-code {
		background: var(--bg);
		padding: 2px 8px;
		border-radius: 4px;
		font-family: monospace;
		font-size: 13px;
		color: var(--accent);
		letter-spacing: 0.5px;
	}

	.registration,
	.downgrade {
		background: var(--bg);
		border: 1px solid var(--border);
		border-radius: 4px;
		padding: 6px 10px;
	}

	.registration {
		font-size: 12px;
		color: var(--text-muted);
	}
	.registration.registered {
		color: var(--success);
	}

	.beta {
		display: grid;
		gap: 4px;
	}

	.beta-row {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 24px;
	}

	.channel {
		margin-inline-end: auto;
		font-size: 12px;
		color: var(--text);
	}

	.included {
		font-size: 12px;
		color: var(--text-muted);
	}

	.beta :global(button:focus-visible) {
		outline: 1px solid var(--color-lab-blue);
		outline-offset: 2px;
	}

	.beta :global(button[aria-busy="true"]) {
		opacity: 1;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.field label {
		font-size: 12px;
		color: var(--text-muted);
	}

	.field input {
		background: var(--bg);
		border: 1px solid var(--border);
		border-radius: 4px;
		padding: 8px 10px;
		color: var(--text);
		font-size: 13px;
		outline: none;
	}
	.field input:focus {
		border-color: var(--accent);
	}
	.field input:disabled {
		opacity: 0.5;
	}

	.hint {
		font-size: 11px;
		color: var(--text-muted);
	}

	.hint.warn {
		color: var(--warning);
	}

	.hint.err {
		color: #ef4444;
	}

	.message {
		font-size: 12px;
		padding: 6px 10px;
		border-radius: 4px;
	}

	.message.error {
		background: rgba(239, 68, 68, 0.15);
		color: #ef4444;
	}

	.message.success {
		background: rgba(74, 222, 128, 0.15);
		color: var(--success);
	}

	.footer {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
		padding: 12px 16px;
		border-top: 1px solid var(--border);
	}

	.btn {
		padding: 6px 16px;
		border-radius: 4px;
		font-size: 13px;
		cursor: pointer;
		border: none;
	}
	.btn:disabled { opacity: 0.5; cursor: not-allowed; }

	.btn.cancel {
		background: transparent;
		color: var(--text-muted);
		border: 1px solid var(--border);
	}
	.btn.cancel:hover:not(:disabled) { color: var(--text); }

	.btn.identify {
		background: var(--accent);
		color: white;
	}
	.btn.identify:hover:not(:disabled) {
		filter: brightness(1.1);
	}
</style>
