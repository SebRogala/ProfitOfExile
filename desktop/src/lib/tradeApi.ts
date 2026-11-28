/**
 * Desktop-only trade types: mercenary trade results from Rust and the
 * listing rows the desktop UI renders. The shared wire types live in
 * trade-types.ts and are re-exported here.
 */

import { getApiBase } from './api';
import { invoke } from '@tauri-apps/api/core';
import { currentDivineRate } from './stores/divine-rate.svelte';
import type { TradeListingDetail, TradeLookupResult } from './trade-types';
export type { TradeLookupResult, TradeListingDetail, TradeSignals } from './trade-types';
export { hasTradeListings } from './trade-types';

export async function fetchRecentListings(gem: string, variant: string): Promise<TradeLookupResult | null> {
	const base = getApiBase();
	if (base === null) throw new Error('Trade server unavailable');
	const response = await fetch(`${base}/trade/lookup`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ gem, variant: variant.replace(/c$/, ''), force: false, cacheOnly: true })
	});
	if (response.status === 204) return null;
	if (response.status !== 200) throw new Error(`Trade lookup failed: ${response.status}`);
	return response.json();
}

export async function refreshRecentListings(gem: string, variant: string): Promise<TradeLookupResult> {
	return invoke<TradeLookupResult>('trade_lookup', {
		gem,
		variant: variant.replace(/c$/, ''),
		divineRate: currentDivineRate() ?? undefined,
		mode: variant.endsWith('c') ? 'dedication' : undefined
	});
}

// --- Mercenary trade result (mirrors Rust MercTradeResult) ---
// Desktop-only: the server knows nothing about mercenary listings, so unlike
// TradeLookupResult these types mirror no Go struct.

export interface MercTradeListing {
	chaosPrice: number | null;
	currency: string;
	amount: number;
	account: string;
	indexedAt: string;
}

export interface MercTradeResult {
	queryHash: string;
	league: string;
	total: number;
	listings: MercTradeListing[];
	floorChaos: number | null;
	medianChaos: number | null;
	fetchedAtMs: number;
	/** The complexity budget forced the query to drop support cells the capture
	 *  read, so it asks a looser question than the panel showed. */
	truncated: boolean;
}

// --- Trade queue events (mirrors Rust TradeQueueEvent) ---

/** Which consumer a queued lookup belongs to (mirrors Rust `TradeSource`). */
export type TradeSource = 'gem' | 'mercenary';

export type TradeQueueEvent =
	| { kind: 'queued'; source: TradeSource; gem: string; position: number; total: number }
	| { kind: 'waiting'; source: TradeSource; gem: string; waitSecs: number; position: number; total: number }
	| { kind: 'fetching'; source: TradeSource; gem: string; position: number; total: number }
	| { kind: 'done'; source: TradeSource; gem: string }
	| { kind: 'error'; source: TradeSource; gem: string; error: string }
	| { kind: 'cancelled'; source: TradeSource; remaining: number };

/**
 * One queue, several consumers: every listener must drop the events that are
 * not its own or it renders another window's progress. Shared so the two gem
 * surfaces (Comparator and its overlay) cannot drift apart on the rule.
 */
export function isSource(event: TradeQueueEvent, source: TradeSource): boolean {
	return event.source === source;
}

export interface TradeQueueDisplay {
	gem?: string;
	position: number;
	total: number;
	status: 'queued' | 'waiting' | 'fetching';
	waitSecs: number;
}

// --- Listings table row ---

/**
 * One row of the shared listings table — the fields both a gem listing and a
 * mercenary listing carry. Anything type-specific (a gem's level/quality) is
 * rendered by the caller's detail snippet, keyed by row index.
 */
export interface TradeListingRow {
	/**
	 * Price normalized to chaos. An unavailable merc conversion is represented
	 * by NaN at this presentation boundary, matching the price formatters.
	 */
	chaosPrice: number;
	/** Raw seller currency. */
	currency: string;
	/** Raw seller amount in `currency`. */
	amount: number;
	/** Seller name; mercenary listings only, gem lookups carry no names. */
	account?: string;
	indexedAt: string;
}

export function toListingRow(detail: TradeListingDetail): TradeListingRow {
	return {
		chaosPrice: detail.chaosPrice,
		currency: detail.currency,
		amount: detail.price,
		indexedAt: detail.indexedAt
	};
}

export function mercListingRow(listing: MercTradeListing): TradeListingRow {
	return {
		chaosPrice: listing.chaosPrice ?? NaN,
		currency: listing.currency,
		amount: listing.amount,
		account: listing.account,
		indexedAt: listing.indexedAt
	};
}

/**
 * How a seller's raw ask is written — the one place, because the same number
 * is printed twice on one card: once in the mercenary headline ("from 5
 * divine") and once in the row below it. A trailing `.0` on every whole price
 * reads as precision the listing does not have.
 *
 * NOT `$lib/price.svelte.ts`: that formats amounts the app COMPUTED in chaos
 * and picks its own unit. A listing carries the currency its seller asked in,
 * and rewriting either half misreports what is on offer.
 */
export function formatListingAmount(amount: number): string {
	return Number.isInteger(amount) ? amount.toString() : amount.toFixed(1);
}

