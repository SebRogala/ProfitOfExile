import { describe, expect, it } from 'vitest';
import { render } from 'svelte/server';

import ExchangeItemPicker from './ExchangeItemPicker.svelte';

const EITHER_ROLE = 'An item matches in either role: the thing traded, or the currency it is quoted in.';

describe('ExchangeItemPicker footnotes', () => {
	it('keep:happy: holds only the either-role line', () => {
		const { body } = render(ExchangeItemPicker, {
			props: {
				items: [],
				categories: [],
				categoryRules: {},
				itemRules: [],
				apiBase: null,
				oncategoryrule: () => {},
				onitemrule: () => {},
				onclose: () => {}
			}
		});
		const footnotes = body.match(/<div class="footnotes[^"]*"[^>]*>([\s\S]*?)<\/div>/)?.[1] ?? '';
		const lines = [...footnotes.matchAll(/<span[^>]*>([\s\S]*?)<\/span>/g)].map((m) => m[1].trim());

		expect(lines).toEqual([EITHER_ROLE]);
		expect(footnotes).not.toContain('Two layers');
		expect(footnotes).not.toContain('Hide wins on conflict');
	});
});
