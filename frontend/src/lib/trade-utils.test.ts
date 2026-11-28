import { describe, it, expect } from 'vitest';
import { tradeSearchBase, baseGemTradeUrl, cheapestCorruptedTradeUrl, buyBaseUrl, baseGemNoQualityUrl, exceptionalSupportTradeUrl } from './trade-utils';
// Shared with the Go (internal/trade) and Rust (desktop/src-tauri trade::query) tests.
import foldVectorsRaw from '../../../internal/trade/testdata/gem-name-fold-vectors.json?raw';

import queryVectorsRaw from '../../../internal/trade/testdata/gem-search-query-vectors.json?raw';

const foldVectors: { name: string; gem: string; tradeName: string }[] = JSON.parse(foldVectorsRaw);
const queryVectors: { name: string; gem: string; variant: string; mode: string; query: any }[] =
	JSON.parse(queryVectorsRaw).cases;
const baseQueryVectors = queryVectors.filter((c) => c.mode === 'normal' && !c.gem.includes(' of '));

const name = 'Kinetic Blast of Clustering';
const builders = [
	['base', (league?: string | null) => baseGemTradeUrl(name, '20/20', league)],
	['Dedication', (league?: string | null) => cheapestCorruptedTradeUrl('RED', false, league)],
	['Normal', (league?: string | null) => buyBaseUrl('20/20', 'RED', league)],
	['GCP', (league?: string | null) => baseGemNoQualityUrl(name, league)]
] as const;

it('keep:regression preserves the Hardcore Allflame base through every gem entry point', () => {
	const base = 'https://www.pathofexile.com/trade/search/Hardcore%20Allflame';
	const cases = [
		['helper', tradeSearchBase('Hardcore Allflame'), ''],
		['base', baseGemTradeUrl(name, '20/20', 'Hardcore Allflame'),
			'{"query":{"type":"Kinetic Blast","status":{"option":"securable"},"filters":{"type_filters":{"filters":{"category":{"option":"gem"}}},"misc_filters":{"filters":{"corrupted":{"option":"false"},"gem_level":{"min":20,"max":20},"quality":{"min":20,"max":20}}},"trade_filters":{"filters":{"sale_type":{"option":"priced"},"collapse":{"option":"true"}}}}},"sort":{"price":"asc"}}'],
		['Dedication', cheapestCorruptedTradeUrl('RED', false, 'Hardcore Allflame'),
			'{"query":{"status":{"option":"securable"},"filters":{"type_filters":{"filters":{"category":{"option":"gem.activegem"}}},"req_filters":{"filters":{"dex":{"max":97},"int":{"max":97}}},"misc_filters":{"filters":{"gem_level":{"min":21},"quality":{"min":23,"max":23},"corrupted":{"option":"true"},"gem_transfigured":{"option":"false"}}},"trade_filters":{"filters":{"sale_type":{"option":"priced"},"collapse":{"option":"true"}}}}},"sort":{"price":"asc"}}'],
		['Normal', buyBaseUrl('20/20', 'RED', 'Hardcore Allflame'),
			'{"query":{"status":{"option":"securable"},"filters":{"type_filters":{"filters":{"category":{"option":"gem.activegem"}}},"req_filters":{"filters":{"dex":{"max":97},"int":{"max":97}}},"misc_filters":{"filters":{"gem_level":{"min":20},"corrupted":{"option":"false"},"quality":{"min":20}}},"trade_filters":{"filters":{"sale_type":{"option":"priced"},"collapse":{"option":"true"}}}}},"sort":{"price":"asc"}}'],
		['GCP', baseGemNoQualityUrl(name, 'Hardcore Allflame'),
			'{"query":{"type":"Kinetic Blast","status":{"option":"securable"},"filters":{"type_filters":{"filters":{"category":{"option":"gem"}}},"misc_filters":{"filters":{"gem_level":{"min":20},"corrupted":{"option":"false"}}},"trade_filters":{"filters":{"sale_type":{"option":"priced"},"collapse":{"option":"true"}}}}},"sort":{"price":"asc"}}'],
		['Exceptional', exceptionalSupportTradeUrl('Hardcore Allflame'),
			'{"query":{"status":{"option":"securable"},"filters":{"type_filters":{"filters":{"category":{"option":"gem.supportgem"}}},"req_filters":{"filters":{"lvl":{"min":76}}},"misc_filters":{"filters":{"gem_level":{"min":3}}}}},"sort":{"price":"asc"}}']
	] as const;

	for (const [label, url, body] of cases) {
		const suffix = body === '' ? '' : `?q=${encodeURIComponent(body)}`;
		expect.soft(url, label).toBe(base + suffix);
	}
});

function query(url: string | null) {
	expect(url).not.toBeNull();
	const parsed = new URL(url!);
	expect(parsed.origin).toBe('https://www.pathofexile.com');
	expect(parsed.pathname).toBe('/trade/search/New%20League');
	const q = JSON.parse(parsed.searchParams.get('q')!);
	expect(q.query.status).toEqual({ option: 'securable' });
	expect(q.sort).toEqual({ price: 'asc' });
	expect(q.query.filters.trade_filters.filters).toEqual({ sale_type: { option: 'priced' }, collapse: { option: 'true' } });
	return q.query;
}

for (const [label, build] of builders) {
	describe(label, () => {
		it.each([undefined, null, '', ' \t\n '])('disables the URL without a resolved league (%j)', league => {
			expect(build(league)).toBeNull();
		});
		it('encodes the resolved league name', () => { query(build('New League')); });
	});
}

describe('query preservation', () => {
	it.each(['1/0', '1/20', '20/0', '20/20'])('retains named base filters for %s', variant => {
		const q = query(baseGemTradeUrl(name, variant, 'New League'));
		expect(q.type).toBe('Kinetic Blast');
		expect(q.filters.type_filters.filters.category).toEqual({ option: 'gem' });
		expect(q.filters.misc_filters.filters).toEqual({
			corrupted: { option: 'false' },
			...(variant.startsWith('20/') ? { gem_level: { min: 20, max: 20 } } : {}),
			...(variant.endsWith('/20') ? { quality: { min: 20, max: 20 } } : {})
		});
	});
	it.each([
		['RED', { dex: { max: 97 }, int: { max: 97 } }],
		['GREEN', { str: { max: 97 }, int: { max: 97 } }],
		['BLUE', { str: { max: 97 }, dex: { max: 97 } }]
	] as const)('retains %s color caps in Normal and Dedication searches', (color, caps) => {
		for (const url of [buyBaseUrl('20/20', color, 'New League'), cheapestCorruptedTradeUrl(color, true, 'New League')]) {
			const q = query(url);
			expect(q.filters.req_filters.filters).toEqual(caps);
			expect(q.filters.type_filters.filters.category).toEqual({ option: 'gem.activegem' });
			expect(q.type).toBeUndefined();
		}
	});
	it.each(['20/0', '20/20'])('retains Normal minimum level and quality bounds for %s', variant => {
		const q = query(buyBaseUrl(variant, 'RED', 'New League'));
		expect(q.filters.misc_filters.filters).toEqual({ gem_level: { min: 20 }, corrupted: { option: 'false' }, quality: variant === '20/0' ? { max: 0 } : { min: 20 } });
	});
	it.each(['1/0', '1/20'])('disables color searches for level-one gems (%s)', variant => {
		expect(buyBaseUrl(variant, 'RED', 'New League')).toBeNull();
	});
	it.each(['21/20', '21/23'])('pins Dedication quality for both pools in %s', variant => {
		for (const transfigured of [false, true]) {
			const q = query(cheapestCorruptedTradeUrl('RED', transfigured, 'New League', variant));
			expect(q.filters.misc_filters.filters).toEqual({ gem_level: { min: 21 }, quality: { min: Number(variant.slice(3)), max: Number(variant.slice(3)) }, corrupted: { option: 'true' }, gem_transfigured: { option: String(transfigured) } });
		}
	});
	it('defaults Dedication to the 21/23 market', () => {
		expect(query(cheapestCorruptedTradeUrl('BLUE', false, 'New League')).filters.misc_filters.filters.quality).toEqual({ min: 23, max: 23 });
	});
	it('leaves GCP recipe quality unrestricted and level without a maximum', () => {
		const q = query(baseGemNoQualityUrl(name, 'New League'));
		expect(q.type).toBe('Kinetic Blast');
		expect(q.filters.type_filters.filters.category).toEqual({ option: 'gem' });
		expect(q.filters.misc_filters.filters).toEqual({ gem_level: { min: 20 }, corrupted: { option: 'false' } });
	});
});

describe('exceptionalSupportTradeUrl', () => {
	it.each([undefined, null, '', ' \t\n '])('disables the URL without a resolved league (%j)', league => {
		expect(exceptionalSupportTradeUrl(league)).toBeNull();
	});

	it('searches the cheapest securable lv 3+ support gems with a level 76+ requirement in the league', () => {
		const parsed = new URL(exceptionalSupportTradeUrl('New League')!);
		expect(`${parsed.origin}${parsed.pathname}`).toBe('https://www.pathofexile.com/trade/search/New%20League');
		expect(JSON.parse(parsed.searchParams.get('q')!)).toEqual({
			query: {
				status: { option: 'securable' },
				filters: {
					type_filters: { filters: { category: { option: 'gem.supportgem' } } },
					req_filters: { filters: { lvl: { min: 76 } } },
					misc_filters: { filters: { gem_level: { min: 3 } } },
				},
			},
			sort: { price: 'asc' },
		});
	});
});

// keep:happy
describe('gem-name fold vectors', () => {
	it.each(foldVectors)('folds $name for both base-gem builders', ({ gem, tradeName }) => {
		expect(query(baseGemTradeUrl(gem, '20/20', 'New League')).type).toBe(tradeName);
		expect(query(baseGemNoQualityUrl(gem, 'New League')).type).toBe(tradeName);
	});
});

// keep:happy
describe('gem search-query vectors', () => {
	expect(baseQueryVectors.length).toBeGreaterThan(0);

	it.each(baseQueryVectors)('builds the shared $name body', ({ gem, variant, query: expectedBody }) => {
		const url = baseGemTradeUrl(gem, variant, 'New League');
		expect(url).not.toBeNull();
		const actual = JSON.parse(new URL(url!).searchParams.get('q')!);
		expect(actual.query).not.toHaveProperty('stats');
		const expected = structuredClone(expectedBody);
		delete expected.query.stats;
		expect(actual).toEqual(expected);
	});
});
