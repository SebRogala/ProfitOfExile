<script lang="ts">
	// The palette, and ONLY the palette. `app.css` would drag in an opaque
	// `body` background, which is the one thing an overlay window must not have;
	// `tokens.css` is the shared `:root` block both layouts declare from, so a
	// component drawn in both windows (`temple/TempleLattice.svelte`) resolves
	// the same colours in each instead of rendering with unset custom properties
	// out here. `src/lib/overlay/overlay-tokens.test.ts` fails if this import
	// goes away.
	import '../../tokens.css';
	import { ssotOkAgeMs, startReadPromptStore, startSsotStore } from '$lib/stores/ssot.svelte';
	import { startOverlayHeartbeat } from '$lib/overlay/overlay-heartbeat';
	import { invoke } from '@tauri-apps/api/core';
	import { reportEditableFocus } from '$lib/read-prompt/editable-focus';

	let { children } = $props();
	$effect(() => reportEditableFocus((editable, active) => {
		void invoke('report_read_editable_focus', { editable, active }).catch(console.error);
	}));
	$effect(() => {
		if (window.location.pathname === '/overlay/prompt') return startReadPromptStore();
	});

	// Overlay windows deliver SSOT by polling get_ssot (WebView2 cross-window
	// events are unreliable). onMount is unreliable in overlay windows, so start
	// the poll from an $effect and return its cleanup.
	$effect(() => startSsotStore());
	// Rust's overlay_health check reads this; it ignores windows it does not gate.
	$effect(() => startOverlayHeartbeat({
		requestFrame: (callback) => requestAnimationFrame(() => callback()),
		setTimeout: (callback, ms) => setTimeout(callback, ms),
		setInterval: (callback, ms) => setInterval(callback, ms),
		clearInterval: (handle) => clearInterval(handle as ReturnType<typeof setInterval>),
		ssotAgeMs: ssotOkAgeMs,
		send: (beat) => invoke('overlay_heartbeat', beat),
		warn: (msg, e) => console.warn(msg, e)
	}));
</script>

<div class="overlay-root">
	{@render children()}
</div>

<style>
	.overlay-root {
		display: contents;
	}

	/* `box-sizing` is deliberately NOT reset here. The widget host needs
	   `border-box` — its boxes are sized in the same pixels their placement is
	   persisted in — but it is the ONE surface that does, and it declares it for
	   itself (`lib/overlay/widgets/WidgetHost.svelte`). This layout is shared by
	   every overlay window. The `/overlay` config-and-preview window predates the
	   widget engine and is laid out under the default `content-box`. Keep its
	   box model local; this shared layout must not reflow it. */
	:global(*) {
		margin: 0;
		padding: 0;
	}
	:global(html) {
		background: transparent !important;
	}
	:global(body) {
		background: transparent !important;
		overflow: hidden;
	}
</style>
