<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { listen } from '@tauri-apps/api/event';
	import { fetchSignalHistory, getApiBase, type GemPlay, type RankingsSort, type SignalTransition } from '$lib/api';
	import { baseGemName, baseGemTradeUrl } from '$lib/trade-utils';
	import { formatPrice, formatPriceParts } from '$lib/price.svelte';
	import { fetchRecentListings, refreshRecentListings, isSource, toListingRow, type TradeListingDetail, type TradeLookupResult, type TradeQueueEvent } from '$lib/tradeApi';
	import TradeListings from '$lib/components/TradeListings.svelte';
	import { ssot } from '$lib/stores/ssot.svelte';
	import { METRIC_TOOLTIPS, TIER_RULES, TIER_RULES_NOTE } from '$lib/tooltips';
	import SignalBadge from './SignalBadge.svelte';
	import Sparkline from './Sparkline.svelte';
	import GemIcon from './GemIcon.svelte';
	import Select from '$lib/components/Select.svelte';
	import Tooltip from '$lib/components/Tooltip.svelte';

	import BuyButton from '$lib/components/BuyButton.svelte';
	import ItemIcon from '$lib/components/ItemIcon.svelte';
	import { CHAOS_ID, DIVINE_ID, currencyIconPath, iconSrc } from '$lib/exchange/view';

	const SORT_OPTIONS = [
		{ value: 'price', label: 'Price' },
		{ value: 'roi', label: 'Raw ROI' },
		{ value: 'riskAdjusted', label: 'Risk-Adj ROI' },
		{ value: 'roiPercent', label: 'ROI%' },
	];

	// The owner fetches the page this table shows: rows arrive filtered, sorted
	// and capped by the server, and render in the order received. The sort and
	// low-confidence controls live here but report up to the owner.
	let {
		plays,
		title = 'Best Plays Now (ALL variants)',
		showVariantColumn = true,
		sort = 'price',
		onSortChange = () => {},
		showLowConf = true,
		onShowLowConfChange = () => {},
		emptyText = '',
	}: {
		plays: GemPlay[];
		title?: string;
		showVariantColumn?: boolean;
		sort?: RankingsSort;
		onSortChange?: (sort: RankingsSort) => void;
		showLowConf?: boolean;
		onShowLowConfChange?: (show: boolean) => void;
		/** Shown under the controls when `plays` is empty; the controls stay mounted. */
		emptyText?: string;
	} = $props();

	let expandedRow = $state<number | null>(null);

	let expandedHistory = $state<SignalTransition[]>([]);
	let historyLoading = $state(false);
	let expandedListings = $state<TradeListingDetail[]>([]);
	let listingsLoading = $state(false);
	let listingsError = $state(false);
	let listingsFetchedAt = $state('');
	let listingsLive = $state(false);
	let refreshNotice = $state('');
	let pendingRefresh = $state<{ name: string; variant: string; generation: number } | null>(null);
	let refreshProgress = $state<'queued' | 'fetching' | 'waiting'>('fetching');
	let refreshWaitSecs = $state(0);
	const refreshTooltip = $derived(ssot.league ? 'Refresh from the trade site. Uses your own trade rate limit.' : 'League not detected');
	const showHeaderRefresh = $derived(listingsError || listingsLive || expandedListings.length > 0);
	let expandedIdentity = $state<{ name: string; variant: string } | null>(null);
	let requestGeneration = 0;

	$effect.pre(() => {
		const gem = expandedRow === null ? null : plays[expandedRow];
		if (expandedIdentity && (gem?.name !== expandedIdentity.name || gem?.variant !== expandedIdentity.variant)) {
			requestGeneration++;
			resetListingsRefresh();
			expandedRow = null;
			expandedIdentity = null;
			expandedListings = [];
			expandedHistory = [];
		}
	});

	onDestroy(() => { requestGeneration++; pendingRefresh = null; });

	onMount(() => {
		let disposed = false;
		const subscription = listen<TradeQueueEvent>('trade-queue', ({ payload: event }) => {
			const pending = pendingRefresh;
			if (disposed || !pending || !isPendingCurrent(pending) || !isSource(event, 'gem')
				|| !('gem' in event) || event.gem !== pending.name) return;
			if (event.kind === 'queued' || event.kind === 'fetching' || event.kind === 'waiting') {
				refreshProgress = event.kind;
				refreshWaitSecs = event.kind === 'waiting' ? event.waitSecs : 0;
			}
		});
		return () => {
			disposed = true;
			subscription.then((stop) => stop()).catch(() => {});
		};
	});

	function resetListingsRefresh() {
		pendingRefresh = null;
		refreshNotice = '';
		listingsFetchedAt = '';
		listingsLive = false;
	}

	function isPendingCurrent(pending: { name: string; variant: string; generation: number }): boolean {
		const gem = expandedRow === null ? null : plays[expandedRow];
		return pending.generation === requestGeneration && gem?.name === pending.name && gem?.variant === pending.variant;
	}

	function setListings(result: TradeLookupResult | null) {
		expandedListings = [...(result?.listings ?? [])].sort((a, b) => a.chaosPrice - b.chaosPrice).slice(0, 3);
		listingsFetchedAt = result?.fetchedAt ?? '';
	}

	function listingsAge(): string {
		if (!listingsFetchedAt) return '';
		const mins = Math.floor((Date.now() - new Date(listingsFetchedAt).getTime()) / 60000);
		if (!Number.isFinite(mins)) return '';
		if (mins < 1) return 'updated <1m ago';
		if (mins < 60) return `updated ${mins}m ago`;
		return `updated ${Math.floor(mins / 60)}h ${mins % 60}m ago`;
	}

	async function refreshListings() {
		if (!ssot.league || listingsLoading || pendingRefresh || !expandedIdentity) return;
		const pending = { ...expandedIdentity, generation: requestGeneration };
		const fetchingEmptyCache = !showHeaderRefresh;
		pendingRefresh = pending;
		refreshProgress = 'fetching';
		refreshWaitSecs = 0;
		refreshNotice = '';
		try {
			const result = await refreshRecentListings(pending.name, pending.variant);
			if (!isPendingCurrent(pending)) return;
			setListings(result);
			listingsLive = true;
			listingsError = false;
		} catch (error) {
			if (!isPendingCurrent(pending)) return;
			const message = String(error);
			if (!message.includes('cancelled')) {
				refreshNotice = message.includes('(429)') ? 'Trade site rate limit hit. Try again later.'
					: fetchingEmptyCache ? 'Fetch failed. Try again.' : 'Refresh failed. Try again.';
			}
		} finally {
			if (isPendingCurrent(pending)) pendingRefresh = null;
		}
	}

	function velocityStr(v: number): string {
		if (v > 0) return `↑${v}`;
		if (v < 0) return `↓${Math.abs(v)}`;
		return '0';
	}

	let historyError = $state(false);

	function toggleRow(i: number) {
		const generation = ++requestGeneration;
		resetListingsRefresh();
		if (expandedRow === i) {
			expandedRow = null;
			expandedIdentity = null;
			expandedHistory = [];
			expandedListings = [];
			return;
		}
		expandedRow = i;
		expandedHistory = [];
		historyLoading = true;
		historyError = false;
		const gem = plays[i];
		const { name, variant } = gem;
		expandedIdentity = { name, variant };
		expandedListings = [];
		listingsLoading = true;
		listingsError = false;
		const isCurrent = () => generation === requestGeneration && expandedRow === i
			&& plays[i]?.name === name && plays[i]?.variant === variant;
		void fetchSignalHistory(name, variant).then((history) => {
			if (isCurrent()) expandedHistory = history;
		}).catch((err) => {
			if (!isCurrent()) return;
			console.warn(`[BestPlays] Signal history failed for ${name}:`, err);
			historyError = true;
		}).finally(() => {
			if (isCurrent()) historyLoading = false;
		});
		void fetchRecentListings(name, variant).then((result) => {
			if (isCurrent()) setListings(result);
		}).catch(() => {
			if (isCurrent()) listingsError = true;
		}).finally(() => {
			if (isCurrent()) listingsLoading = false;
		});
	}
</script>

{#snippet currency(value: number, size: number = 18)}
	{@const parts = formatPriceParts(value)}
	<span class="amt" class:big={size === 20}>
		{parts.amount}
		{#if parts.unit}
			<ItemIcon src={iconSrc(getApiBase(), currencyIconPath(parts.unit === 'd' ? DIVINE_ID : CHAOS_ID))} alt={parts.unit === 'd' ? 'Divine Orb' : 'Chaos Orb'} {size} />
		{/if}
	</span>
{/snippet}

<div class="plays-header">
	<h3 class="plays-title">{title}</h3>
	<div class="plays-controls">
		<label class="control-label">
			Sort:
			<Select bind:value={() => sort, (v) => onSortChange(v as RankingsSort)} options={SORT_OPTIONS} />
		</label>
		<Tooltip text="Show gems with very few listings (unreliable prices)"><label class="low-conf-toggle">
			<input type="checkbox" checked={showLowConf} onchange={(e) => onShowLowConfChange(e.currentTarget.checked)} />
			<span>Low confidence</span>
		</label></Tooltip>
	</div>
</div>

{#if plays.length > 0}
<div class="table-scroll">
<table class="plays-table">
	<thead>
		<tr>
			<th class="col-name"><Tooltip text="Transfigured gem name">Gem</Tooltip></th>
			{#if showVariantColumn}<th class="col-var"><Tooltip text="Gem variant: level/quality (e.g. 20/20 = level 20, 20% quality)">Var</Tooltip></th>{/if}
			<th class="col-tier"><Tooltip text={`<b>Price Tier</b> — per variant, dynamic boundaries.<br><br><span style='color:#fbbf24'>TOP</span> — ${TIER_RULES.TOP}<br><span style='color:#fb923c'>HIGH</span> — ${TIER_RULES.HIGH}<br><span style='color:#c084fc'>MID-HIGH</span> — ${TIER_RULES['MID-HIGH']}<br><span style='color:#94a3b8'>MID</span> — ${TIER_RULES.MID}<br><span style='color:#64748b'>LOW</span> — ${TIER_RULES.LOW}<br><span style='color:#475569'>FLOOR</span> — ${TIER_RULES.FLOOR}<br><span style='color:#eab308'>UNRATED</span> — ${TIER_RULES.UNRATED}<br><br>${TIER_RULES_NOTE}`}>Tier</Tooltip></th>
			<th class="col-num"><Tooltip text="Current ninja price of the transfigured gem">Price</Tooltip></th>
			<th class="col-num"><Tooltip text={sort === 'riskAdjusted' ? 'Risk-adjusted ROI: raw ROI weighted by sellability and market stability' : METRIC_TOOLTIPS.ROI}>{sort === 'riskAdjusted' ? 'Adj ROI' : 'ROI'}</Tooltip></th>
			<th class="col-signal"><Tooltip text="<b>Market Signal + Sell Confidence</b><br><br><b>Signals</b> (current market behavior):<br>• <span style='color:#5eead4'>STABLE</span> — Steady price, safe to sell at listed<br>• <span style='color:#94a3b8'>UNCERTAIN</span> — Direction unclear (accuracy &lt;50%, showing raw data)<br>• <span style='color:#eab308'>HERD</span> — Farmers flooding in, price + listings surging<br>• <span style='color:#ef4444'>DUMPING</span> — Price crashing with rising supply<br>• <span style='color:#a855f7'>RECOVERY</span> — Supply draining, potential price recovery<br>• <span style='color:#22c55e'>DEMAND</span> — Listings draining, buyers absorbing supply<br>• <span style='color:#eab308'>CAUTION</span> — Short-term volatility, check history<br><br><b>Sell Confidence</b> (can you sell near listed price?):<br>• <span style='color:#22c55e'>✓ SAFE</span> — Liquid + stable, sell confidently<br>• <span style='color:#eab308'>• FAIR</span> — Moderate risk, may need patience<br>• <span style='color:#ef4444'>✗ RISKY</span> — Thin market or volatile, undercut aggressively">Signal</Tooltip></th>
			<th class="col-sell"><Tooltip text="Sellability score 0-100. How quickly you can sell this gem. Based on listings, demand velocity, and price tier.">Sell</Tooltip></th>
			<th class="col-signals"><Tooltip text="Window: CLOSED, BREWING, OPENING, OPEN, CLOSING, EXHAUSTED. Advanced: BREAKOUT, COMEBACK, POTENTIAL, CASCADE, PRICE_MANIPULATION.">Signals</Tooltip></th>
			<th class="col-num"><Tooltip text="Current listings on trade. The colored number is the 6h velocity — how many listings appeared (+) or disappeared (-) in the last 6 hours.">Listings</Tooltip></th>
			<th class="col-spark"><Tooltip text="Price sparkline over the last 12 hours. Shows recent price trend at a glance.">12h</Tooltip></th>
		</tr>
	</thead>
	<tbody>
		{#each plays as gem, i}
			<tr
				class="play-row"
				class:row-even={i % 2 === 0}
				onclick={() => toggleRow(i)}
			>
				<td class="col-name gem-name">
					<GemIcon name={gem.name} size={40} />
					<span>{gem.name}</span>
				</td>
				{#if showVariantColumn}<td class="col-var">{gem.variant}</td>{/if}
				<td class="col-tier">
					<span class="tier-badge tier-{gem.priceTier.toLowerCase()}" class:low-conf={gem.lowConfidence}>{gem.priceTier}</span>
				</td>
				<td class="col-num price-val">{formatPrice(gem.transPrice)}</td>
				<td class="col-num roi-val">
					{#if gem.confidence === 'NO_BASE'}
						<Tooltip text="Base gem is not listed on poe.ninja yet, so ROI can't be computed. The gem's own price is real — common right after a league start."><span class="roi-unknown">—</span></Tooltip>
					{:else}
						{sort === 'riskAdjusted' ? gem.weightedRoi : gem.roi}c
					{/if}
				</td>
				<td class="col-signal">
					<SignalBadge signal={gem.signal} />
					{#if gem.sellConfidence}
						<SignalBadge signal={gem.sellConfidence} type="confidence" extraTooltip={gem.tradeConfidenceNote} />
					{/if}
				</td>
				<td class="col-sell">
					<Tooltip text="{gem.sellabilityLabel} ({gem.sellability})"><span class="sell-score sell-{gem.sellabilityLabel.toLowerCase().replace(' ', '-')}">{gem.sellability}</span></Tooltip>
				</td>
				<td class="col-signals">
					<SignalBadge signal={gem.windowSignal} type="window" />
					{#if gem.advancedSignal}
						<SignalBadge signal={gem.advancedSignal} type="advanced" />
					{/if}
				</td>
				<td class="col-listings" title="{gem.transListings} listings now. {gem.baseVelocity > 0 ? '+' + gem.baseVelocity + '/h new (sellers flooding in)' : gem.baseVelocity < 0 ? gem.baseVelocity + '/h fewer (supply draining)' : 'No change'}">
					<span class="lst-count">{gem.transListings}</span>
					{#if gem.baseVelocity > 0}
						<span class="vel-up">+{gem.baseVelocity}</span>
					{:else if gem.baseVelocity < 0}
						<span class="vel-down">{gem.baseVelocity}</span>
					{/if}
				</td>
				<td class="col-spark"><Sparkline data={gem.sparkline} width={100} height={24} /></td>
			</tr>
			{#if expandedRow === i}
				<tr class="expanded-row">
					<td colspan={showVariantColumn ? 10 : 9} class="expanded-cell">
						<div class="expanded-content">
							<div class="detail-grid">
								<section class="detail-card">
									<div class="eyebrow"><span class="step">1</span> Buy</div>
									<div class="fact" class:two={!gem.name.includes(' of ')}>
										<span class="fact-label">Base <span class="var">{gem.variant}</span></span>
										{#if gem.confidence === 'NO_BASE'}<span class="amt muted">not listed</span>{:else}{@render currency(gem.basePrice, 18)}{/if}
										{#if gem.name.includes(' of ')}
											{@const url = baseGemTradeUrl(gem.name, gem.variant, ssot.league)}
											<span class="btn-cell"><Tooltip text={url ? `Buy ${baseGemName(gem.name)} (${gem.variant})` : 'League not detected'}><BuyButton label="BUY" href={url} width="fixed" name={url ? `Buy ${baseGemName(gem.name)} (${gem.variant})` : 'League not detected'} /></Tooltip></span>
										{/if}
									</div>
									{#if gem.gcpRecipeCost > 0}
										<div class="sub">
											<div class="fact" class:two={!gem.name.includes(' of ')}>
												<span class="fact-label recipe-label"><span class="gcp-label">GCP recipe</span>
													<span class="delta" class:delta-good={gem.gcpRecipeSaves >= 0} class:delta-bad={gem.gcpRecipeSaves < 0}>
														{gem.gcpRecipeSaves >= 0 ? 'saves' : 'costs'} {@render currency(Math.abs(gem.gcpRecipeSaves), 16)}{#if gem.gcpRecipeSaves < 0} more{/if}
													</span>
												</span>
												{@render currency(gem.gcpRecipeCost, 18)}
											</div>
											<div class="fact" class:two={!gem.name.includes(' of ')}>
												<span class="fact-label">20/0 base</span>
												{@render currency(gem.gcpRecipeBase, 18)}
												{#if gem.name.includes(' of ')}
													{@const url = baseGemTradeUrl(gem.name, '20/0', ssot.league)}
													<span class="btn-cell"><Tooltip text={url ? `Buy ${baseGemName(gem.name)} (20/0)` : 'League not detected'}><BuyButton label="BUY" href={url} width="fixed" name={url ? `Buy ${baseGemName(gem.name)} (20/0)` : 'League not detected'} /></Tooltip></span>
												{/if}
											</div>
											<div class="fact" class:two={!gem.name.includes(' of ')}>
												<span class="fact-label term">+ <ItemIcon src={iconSrc(getApiBase(), currencyIconPath('Metadata/Items/Currency/CurrencyGemQuality'))} alt="Gemcutter's Prism" size={18} /> GCPs</span>
												{@render currency(gem.gcpRecipeCost - gem.gcpRecipeBase, 18)}
											</div>
										</div>
									{/if}
								</section>
								<section class="detail-card">
									<div class="eyebrow"><span class="step">2</span> Sell</div>
									<div class="fact two">
										<span class="fact-label">Transfigured <span class="var">{gem.variant}</span></span>
										<div class="sell-price">
											{@render currency(gem.transPrice, 20)}
											{#if formatPriceParts(gem.transPrice).unit === 'd'}
												<span>{formatPrice(gem.transPrice, 'chaos')}</span>
											{/if}
										</div>
									</div>
									{#if gem.sellUrgency}
										<span class="urgency urgency-{gem.sellUrgency.toLowerCase().replace('_', '-')}">{gem.sellUrgency.replace('_', ' ')}</span>
										<div class="reason">{gem.sellReason}</div>
									{/if}
									{#if gem.tierAction}
										<div class="tier-line"><span class="tier-label">Tier</span><span class="tier-badge tier-{gem.priceTier.toLowerCase()}" class:low-conf={gem.lowConfidence}>{gem.priceTier}</span><span>{gem.tierAction}</span></div>
									{/if}
								</section>
								<section class="detail-card">
									<div class="eyebrow">Market</div>
									<div class="fact two"><span class="fact-label">Liquidity</span><span class="val">{gem.liquidityTier}</span></div>
									<div class="fact two"><span class="fact-label">Color</span><span class="val color-{gem.color.toLowerCase()}"><span class="color-dot"></span>{gem.color}</span></div>
									<div class="fact two"><span class="fact-label">Sellability</span><span class="val sell-{gem.sellabilityLabel.toLowerCase().replace(' ', '-')}">{gem.sellabilityLabel} · {gem.sellability}</span></div>
								</section>
							</div>
							<div class="history-listings">
							<section class="history">
								<div class="eyebrow">Signal history
									{#if historyLoading}<span class="hist-none">Loading…</span>
									{:else if historyError}<span class="hist-none">History unavailable</span>
									{:else if expandedHistory.length === 0}<span class="hist-none">No signal changes</span>{/if}
								</div>
								{#if !historyLoading && !historyError && expandedHistory.length > 0}
									<div class="hist-grid">
										{#each expandedHistory as h}
											<span class="hist-time">{h.time}</span>
											<SignalBadge signal={h.from} />
											<span class="hist-arrow">→</span>
											<SignalBadge signal={h.to} />
											<span class="hist-reason">{h.reason}</span>
											<span class="hist-listings"><b>{h.listings}</b> listings</span>
										{/each}
									</div>
								{/if}
							</section>
							<section class="recent-listings">
								<div class="eyebrow">Recent listings
									<div class="listings-meta">
										<span aria-live="polite"><span class="trade-cache-age">
											{#if pendingRefresh}
												{#if refreshProgress === 'waiting' && refreshWaitSecs > 0}
													<Tooltip text="Waiting for your trade rate limit"><span class="listings-wait">Waiting {Math.ceil(refreshWaitSecs)}s</span></Tooltip>
												{:else}<span class="listings-fetching">{refreshProgress === 'queued' ? 'Queued' : 'Fetching'}</span>{/if}
											{:else}{listingsAge()}{/if}
										</span></span>
										{#if !listingsLoading && showHeaderRefresh}
											<Tooltip text={refreshTooltip}><button class="trade-action-btn" class:trade-refresh-error={!!refreshNotice}
												aria-label="Refresh listings" disabled={!ssot.league || !!pendingRefresh} aria-busy={!!pendingRefresh}
												onclick={refreshListings}>{#if pendingRefresh}<span class="listings-btn-spinner" aria-hidden="true"></span>{:else}&#8635;{/if}</button></Tooltip>
										{/if}
									</div>
								</div>
								<div aria-live="polite">{#if refreshNotice}<div class="trade-error-reason">{refreshNotice}</div>{/if}</div>
								{#if listingsLoading}
									<div class="listing-state">Loading listings…</div>
								{:else if listingsError}
									<div class="listing-state">Listings unavailable</div>
								{:else if expandedListings.length === 0}
									<div class="listing-state">{listingsLive ? 'No listings on trade' : 'No recent listings'}</div>
									{#if !listingsLive}
										<div class="trade-empty"><Tooltip text={refreshTooltip}><button class="trade-action-btn trade-fetch-btn" class:trade-refresh-error={!!refreshNotice}
											disabled={!ssot.league || !!pendingRefresh} aria-busy={!!pendingRefresh} onclick={refreshListings}>
											{#if pendingRefresh}<span class="listings-btn-spinner" aria-hidden="true"></span>{:else}&#8635;{/if} Fetch listings
										</button></Tooltip></div>
									{/if}
								{:else}
									<TradeListings rows={expandedListings.map(toListingRow)} />
								{/if}
							</section>
							</div>
						</div>
					</td>
				</tr>
			{/if}
		{/each}
	</tbody>
</table>
</div>
{:else}
<div class="plays-empty">{emptyText}</div>
{/if}

<style>
	.plays-empty {
		color: var(--color-lab-text-secondary);
		font-size: 0.9375rem;
		padding: 16px 0;
	}
	.plays-header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 16px;
	}
	.plays-title {
		font-size: 1.0625rem;
		font-weight: 700;
		color: var(--color-lab-text);
		margin: 0;
	}
	.plays-controls {
		display: flex;
		gap: 16px;
		align-items: center;
	}
	.control-label {
		color: var(--color-lab-text-secondary);
		font-size: 0.875rem;
		display: flex;
		align-items: center;
		gap: 6px;
	}
	.table-scroll {
		container-type: inline-size;
		max-height: 590px;
		overflow-y: auto;
		scrollbar-color: rgba(255, 255, 255, 0.15) transparent;
		scrollbar-width: thin;
	}
	.table-scroll::-webkit-scrollbar {
		width: 6px;
	}
	.table-scroll::-webkit-scrollbar-track {
		background: transparent;
	}
	.table-scroll::-webkit-scrollbar-thumb {
		background: rgba(255, 255, 255, 0.15);
		border-radius: 3px;
	}
	.table-scroll::-webkit-scrollbar-thumb:hover {
		background: rgba(255, 255, 255, 0.25);
	}
	.plays-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.9375rem;
		table-layout: fixed;
	}
	.plays-table th {
		text-align: left;
		color: var(--color-lab-text-secondary);
		font-weight: 600;
		font-size: 0.8125rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		padding: 10px 12px;
		border-bottom: 1px solid var(--color-lab-border);
		position: sticky;
		top: 0;
		background: var(--color-lab-surface);
	}
	.plays-table td {
		padding: 14px 12px;
		color: var(--color-lab-text);
		border-bottom: 1px solid rgba(42, 45, 55, 0.5);
	}
	.play-row {
		cursor: pointer;
	}
	.play-row:hover {
		background: rgba(59, 130, 246, 0.05);
	}
	.row-even {
		background: rgba(26, 29, 39, 0.5);
	}
	.col-name {
		width: 280px;
	}
	.gem-name {
		display: flex;
		align-items: center;
		gap: 10px;
		font-weight: 600;
		white-space: nowrap;
	}
	.col-var {
		width: 55px;
		white-space: nowrap;
		color: var(--color-lab-text-secondary);
		font-size: 0.875rem;
	}
	.col-num {
		width: 70px;
		text-align: left;
		white-space: nowrap;
	}
	.col-signal {
		width: 180px;
	}
	.col-signal :global(.signal-badge + .signal-badge) {
		margin-left: 4px;
	}
	.col-signals {
		width: 224px;
	}
	.col-signals :global(.signal-badge + .signal-badge) {
		margin-left: 6px;
	}
	.col-spark {
		width: 110px;
	}
	.price-val {
		color: var(--color-lab-text);
		font-weight: 600;
	}
	.roi-val {
		color: var(--color-lab-green);
		font-weight: 700;
	}
	.roi-unknown {
		color: var(--color-lab-text-secondary);
		font-weight: 400;
	}
	.cv-val {
		color: var(--color-lab-text-secondary);
	}
	.cv-high {
		color: var(--color-lab-yellow);
	}
	.col-listings {
		white-space: nowrap;
	}
	.lst-count {
		font-weight: 600;
		margin-right: 6px;
	}
	.vel-up {
		font-size: 0.75rem;
		color: var(--color-lab-red);
		font-weight: 700;
		padding: 1px 5px;
		background: rgba(239, 68, 68, 0.1);
	}
	.vel-down {
		font-size: 0.75rem;
		color: var(--color-lab-green);
		font-weight: 700;
		padding: 1px 5px;
		background: rgba(34, 197, 94, 0.1);
	}
	.expanded-row {
		background: var(--color-lab-bg);
	}
	.expanded-cell {
		padding: 14px 18px !important;
	}

	.expanded-content {
		position: sticky;
		left: 18px;
		width: calc(100cqi - 36px);
		font-size: 0.875rem;
		color: var(--color-lab-text-secondary);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.detail-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 10px; }
	.detail-card { background: var(--color-lab-surface); border: 1px solid var(--color-lab-border); padding: 10px 14px 12px; display: flex; flex-direction: column; gap: 8px; min-width: 0; }
	.eyebrow { font-size: 0.6875rem; font-weight: 700; letter-spacing: 0.06em; text-transform: uppercase; color: var(--color-lab-text-secondary); display: flex; align-items: center; gap: 6px; }
	.step { color: var(--color-lab-text); background: var(--color-lab-border); width: 16px; height: 16px; display: inline-flex; align-items: center; justify-content: center; font-size: 0.625rem; }
	.fact { display: grid; grid-template-columns: minmax(0, 1fr) auto 56px; align-items: center; column-gap: 8px; min-height: 26px; }
	.fact.two { grid-template-columns: minmax(0, 1fr) auto; }
	.btn-cell { justify-self: end; }
	.fact .btn-cell :global(.buy-btn) { width: 56px; }
	.fact-label { min-width: 0; }
	.fact > .amt { justify-self: end; }
	.recipe-label { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }
	.var { color: var(--color-lab-text-secondary); font-size: 0.75rem; margin-left: 4px; }
	.amt { display: inline-flex; align-items: center; gap: 3px; color: var(--color-lab-text); font-weight: 600; white-space: nowrap; font-variant-numeric: tabular-nums; }
	.amt.big { font-size: 1rem; font-weight: 700; }
	.sell-price { display: flex; flex-direction: column; align-items: flex-end; gap: 2px; }
	.amt.muted { color: var(--color-lab-text-secondary); }
	.sub { border-top: 1px dashed var(--color-lab-border); padding-top: 8px; display: flex; flex-direction: column; gap: 6px; }
	.gcp-label { color: #fbbf24; font-weight: 600; font-size: 0.8125rem; white-space: nowrap; }
	.term { display: inline-flex; align-items: center; gap: 4px; white-space: nowrap; }
	.delta { font-size: 0.75rem; font-weight: 700; padding: 1px 6px; display: inline-flex; align-items: center; gap: 3px; white-space: nowrap; }
	.delta .amt { color: inherit; font-weight: inherit; }
	.delta-good { color: var(--color-lab-green); background: rgba(34, 197, 94, 0.1); }
	.delta-bad { color: var(--color-lab-red); background: rgba(239, 68, 68, 0.1); }
	.urgency { align-self: flex-start; display: inline-flex; padding: 3px 10px; font-size: 0.8125rem; font-weight: 600; letter-spacing: 0.02em; white-space: nowrap; }
	.urgency-sell-now { color: var(--color-lab-red); background: rgba(239, 68, 68, 0.12); }
	.urgency-undercut { color: #fb923c; background: rgba(251, 146, 60, 0.12); }
	.urgency-hold { color: var(--color-lab-green); background: rgba(34, 197, 94, 0.12); }
	.urgency-wait { color: var(--color-lab-text-secondary); background: rgba(156, 163, 175, 0.08); }
	.reason { color: var(--color-lab-text); font-size: 0.8125rem; line-height: 1.4; }
	.tier-line { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px; font-size: 0.8125rem; }
	.tier-label { font-size: 0.6875rem; font-weight: 700; letter-spacing: 0.06em; text-transform: uppercase; }
	.val { font-weight: 600; white-space: nowrap; }
	.val:not([class*='color-']):not([class*='sell-']) { color: var(--color-lab-text); }
	.color-dot { width: 10px; height: 10px; display: inline-block; border-radius: 50%; margin-right: 6px; background: currentColor; }
	.history-listings { display: grid; grid-template-columns: minmax(0, 2fr) minmax(180px, 1fr); gap: 10px; }
	.history, .recent-listings { background: var(--color-lab-surface); border: 1px solid var(--color-lab-border); padding: 10px 14px; min-width: 0; }
	.history { overflow-x: auto; }
	.listing-state { margin-top: 8px; font-size: 0.8125rem; font-style: italic; }
	.listings-meta { display: flex; align-items: center; gap: 8px; margin-left: auto; }
	.trade-cache-age { color: var(--color-lab-text-muted, #888); font-size: 0.75rem; font-weight: 400; text-transform: none; letter-spacing: normal; white-space: nowrap; }
	.listings-wait { color: var(--color-lab-yellow); }
	.listings-fetching { color: var(--color-lab-text-secondary); }
	.recent-listings .eyebrow { min-height: 26px; }
	.trade-action-btn { background: rgba(42, 45, 55, 0.6); border: 1px solid var(--color-lab-border); color: var(--color-lab-text-secondary); padding: 4px 8px; font-size: 0.75rem; display: inline-flex; align-items: center; justify-content: center; cursor: pointer; font-family: inherit; line-height: 1.4; }
	.trade-action-btn:hover:enabled { color: var(--color-lab-text); border-color: var(--color-lab-text-secondary); }
	.trade-action-btn:disabled { cursor: default; }
	.trade-action-btn:disabled:not([aria-busy='true']) { opacity: 0.5; }
	.recent-listings .trade-action-btn:focus-visible { outline: 1px solid var(--color-lab-blue); outline-offset: 2px; }
	.trade-empty { padding: 6px 0; }
	.trade-fetch-btn { font-size: 0.8125rem; padding: 5px 14px; }
	.trade-refresh-error { color: var(--color-lab-red); border-color: rgba(239, 68, 68, 0.6); background: rgba(239, 68, 68, 0.2); }
	.trade-error-reason { margin-top: 6px; padding: 5px 8px; font-size: 0.75rem; color: #fca5a5; background: rgba(239, 68, 68, 0.1); border-left: 3px solid var(--color-lab-red); }
	.listings-btn-spinner { display: inline-block; width: 10px; height: 10px; border: 2px solid var(--color-lab-border); border-top-color: var(--color-lab-text-secondary); border-radius: 50%; transform: rotate(45deg); margin: 2px 1px; animation: listings-spin 0.8s linear infinite; }
	.trade-fetch-btn .listings-btn-spinner { margin: 0 4px 0 0; }
	@keyframes listings-spin { to { transform: rotate(405deg); } }
	@container (max-width: 640px) { .history-listings { grid-template-columns: minmax(0, 1fr); } }
	.hist-grid { display: grid; grid-template-columns: 52px auto 18px auto 1fr auto; column-gap: 10px; row-gap: 6px; align-items: center; margin-top: 8px; }
	.hist-time { color: var(--color-lab-text); font-weight: 600; font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
	.hist-arrow { font-size: 1.125rem; text-align: center; }
	.hist-reason { font-size: 0.8125rem; }
	.hist-listings { font-size: 0.8125rem; text-align: right; white-space: nowrap; }
	.hist-listings b { color: var(--color-lab-text); font-weight: 600; }
	.hist-none { font-size: 0.8125rem; margin-left: 8px; font-weight: 400; text-transform: none; letter-spacing: 0; font-style: italic; }
	/* Tier badge */
	.col-tier { width: 80px; }
	.tier-badge {
		font-size: 0.75rem;
		font-weight: 700;
		padding: 2px 8px;
		letter-spacing: 0.03em;
		white-space: nowrap;
		text-align: center;
	}
	.tier-top { color: #fbbf24; background: rgba(251, 191, 36, 0.12); }
	.tier-high { color: #fb923c; background: rgba(251, 146, 60, 0.12); }
	.tier-mid-high { color: #c084fc; background: rgba(192, 132, 252, 0.12); }
	.tier-mid { color: #94a3b8; background: rgba(148, 163, 184, 0.12); }
	.tier-low { color: #64748b; background: rgba(100, 116, 139, 0.1); }
	.tier-floor { color: #475569; background: rgba(71, 85, 105, 0.08); }
	.tier-chaotic { color: #f87171; background: rgba(248, 113, 113, 0.15); }
	.tier-unrated { color: var(--color-lab-yellow); background: transparent; border: 1px solid rgba(234, 179, 8, 0.6); padding: 1px 7px; }
	.low-conf { opacity: 0.5; border: 1px dashed currentColor; }
	.low-conf-toggle {
		display: inline-flex;
		align-items: center;
		gap: 0.375rem;
		font-size: 0.8125rem;
		color: var(--color-lab-text-secondary);
		cursor: pointer;
		user-select: none;
	}
	.low-conf-toggle input { accent-color: var(--color-lab-yellow, #eab308); cursor: pointer; }

	/* Sellability */
	.col-sell { width: 55px; }
	.sell-score {
		font-weight: 700;
		font-size: 0.875rem;
	}
	.sell-fast-sell { color: var(--color-lab-green); }
	.sell-good { color: #86efac; }
	.sell-moderate { color: var(--color-lab-yellow); }
	.sell-slow { color: #fb923c; }
	.sell-unlikely { color: var(--color-lab-red); }

	.color-red { color: var(--color-lab-red); }
	.color-green { color: var(--color-lab-green); }
	.color-blue { color: var(--color-lab-blue); }

</style>
