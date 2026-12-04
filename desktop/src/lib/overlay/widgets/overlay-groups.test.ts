/**
 * What Settings → Overlay Positions lists, and what each row says.
 *
 * Both halves fail SILENTLY on screen, which is why they are tested here rather
 * than left to the page: a group drawn without its feature is a control that
 * places an overlay the device can never open, and a geometry line that reads
 * "Not set" for a widget that is in fact placed sends the user to reconfigure
 * something that was already fine.
 */
import { describe, expect, it } from 'vitest';
import { canStartConfigure, overlayGroups, widgetGeometryText } from './overlay-groups';
import { anchoredWidgetsFor, placeableWidgetsFor, type WidgetSpec } from './widget-registry';
import { LAB_WINDOW_LABEL, MERCENARY_WINDOW_LABEL, PROMPT_WINDOW_LABEL, TEMPLE_WINDOW_LABEL } from '../manager';

const ALL_GRANTS = { merc: true, temple: true, beta: true };
const NO_GRANTS = { merc: false, temple: false, beta: false };
const NO_MERC = { merc: false, temple: true, beta: false };
const MERC_ONLY = { merc: true, temple: false, beta: false };
const NO_BETA = { merc: true, temple: true, beta: false };
const FILL: WidgetSpec = {
	id: 'test.fill',
	module: 'test',
	label: 'Fill',
	defaults: { x: 40, y: 40, w: 400, h: 200 },
	resizable: true,
	fill: true
};
const FILL_FIXED: WidgetSpec = { ...FILL, id: 'test.fill-fixed', resizable: false };

describe('the Overlay Positions groups', () => {
	it('lists Lab, Merc, Temple, Boss loot and Read prompt in that order for a fully granted device', () => {
		expect(overlayGroups(ALL_GRANTS).map((group) => group.heading)).toEqual([
			'Lab',
			'Merc',
			'Temple',
			'Boss loot',
			'Read prompt'
		]);
	});

	it('lists the read prompt as a placeable widget under its own window', () => {
		const prompt = overlayGroups(NO_GRANTS).find((group) => group.heading === 'Read prompt');
		expect(prompt?.widgets.map((row) => [row.spec.id, row.placeable])).toEqual([['prompt.read', true]]);
		expect(prompt?.configureModule).toBe(PROMPT_WINDOW_LABEL);
	});

	it('lists the Lab widgets under the Lab window', () => {
		const lab = overlayGroups(ALL_GRANTS).find((group) => group.heading === 'Lab');
		expect(lab?.widgets.map((row) => [row.spec.id, row.placeable])).toEqual([
			['lab.comparator', true],
			['lab.compass', true],
			['lab.pathstrip', true],
			['lab.timer', true],
			['lab.fontalerts', true]
		]);
		expect(lab?.configureModule).toBe(LAB_WINDOW_LABEL);
	});

	it('lists the Merc widget row and Configure button', () => {
		const merc = overlayGroups(ALL_GRANTS).find((group) => group.heading === 'Merc');
		expect(merc?.widgets.map((row) => [row.spec.id, row.placeable])).toEqual([
			['mercenary.verdict', true]
		]);
		expect(merc?.configureModule).toBe(MERCENARY_WINDOW_LABEL);
	});

	it('drops the whole Merc group, widget row included, without the merc feature', () => {
		const groups = overlayGroups(NO_MERC);
		expect(groups.map((group) => group.heading)).toEqual(['Lab', 'Temple', 'Read prompt']);
		expect(groups.flatMap((group) => group.widgets.map((row) => row.spec.id))).not.toContain(
			'mercenary.verdict'
		);
	});

	// keep:regression (POE-549)
	it('lists the Temple group without the temple feature', () => {
		expect(overlayGroups(MERC_ONLY).map((group) => group.heading)).toEqual([
			'Lab',
			'Merc',
			'Temple',
			'Read prompt'
		]);
	});

	it('still lists Lab and the read prompt for a device with no features at all', () => {
		// The lab overlays, Temple and the read prompt are ungated; a device that
		// lost every grant must not lose the sections it always had.
		expect(overlayGroups(NO_GRANTS).map((group) => group.heading)).toEqual(['Lab', 'Temple', 'Read prompt']);
	});

	it('takes the Temple rows from the widget registry rather than a second list', () => {
		const temple = overlayGroups(ALL_GRANTS).find((group) => group.heading === 'Temple');
		expect(temple?.widgets.map((row) => row.spec.id)).toEqual([
			...placeableWidgetsFor(TEMPLE_WINDOW_LABEL).map((widget) => widget.id),
			...anchoredWidgetsFor(TEMPLE_WINDOW_LABEL).map((widget) => widget.id)
		]);
	});

	it('lists an anchored widget too, so it keeps a Show switch', () => {
		// POE-244 review: the panel-side advice widget is placed by the module,
		// so it has no stored rectangle — but dropping its row took away the
		// only control the user has for that surface, and it became the one
		// overlay thing with no way to switch it off. The row is here; the FLAG
		// is what tells the page not to print a placement it does not have.
		// (POE-249 replaced the kill callout with `temple.offers`; the row's
		// shape is unchanged, and the id is what moved.)
		const temple = overlayGroups(ALL_GRANTS).find((group) => group.heading === 'Temple');
		expect(temple?.widgets.map((row) => [row.spec.id, row.placeable])).toEqual([
			['temple.door', true],
			['temple.offers', false]
		]);
	});

	it('offers Configure only while there is something draggable to arrange', () => {
		// An anchored row must not enable the button on its own: a config session
		// over zero frames is an interactive monitor-sized rectangle with a
		// Save/Cancel bar for nothing.
		const temple = overlayGroups(ALL_GRANTS).find((group) => group.heading === 'Temple');
		expect(temple?.configureModule).toBe(TEMPLE_WINDOW_LABEL);
		expect(temple?.widgets.filter((row) => row.placeable).length).toBeGreaterThan(0);
	});

	it('gives every group it returns something to draw', () => {
		// There is no empty-group filter, so this is the table's own invariant: a
		// heading with no widget rows reads as a feature that failed to load.
		for (const group of overlayGroups(ALL_GRANTS)) {
			expect(group.widgets.length).toBeGreaterThan(0);
		}
	});

	it('offers Configure widgets for each placeable widget module', () => {
		expect(
			overlayGroups(ALL_GRANTS).map((group) => [group.heading, group.configureModule])
		).toEqual([
			['Lab', LAB_WINDOW_LABEL],
			['Merc', MERCENARY_WINDOW_LABEL],
			['Temple', TEMPLE_WINDOW_LABEL],
			['Boss loot', 'loot'],
			['Read prompt', PROMPT_WINDOW_LABEL]
		]);
	});
});

describe('a widget row geometry line', () => {
	it('says the placement is unset when Rust holds no row for the widget', () => {
		expect(widgetGeometryText(undefined)).toBe('Not set');
	});

	it('prints the stored physical rectangle for a widget the user resized', () => {
		expect(
			widgetGeometryText({ x: 120, y: 64, width: 300, height: 220, visible: true })
		).toBe('(120, 64) 300×220');
	});

	it('calls a zero-size row content-sized rather than printing 0×0', () => {
		// This is what Save writes for a widget that was moved but never resized
		// (`sizeToPersist`), and `placementFor` reads it back as "let the content
		// decide" — so `0×0` would describe a widget as collapsed to nothing.
		expect(widgetGeometryText({ x: 40, y: 40, width: 0, height: 0, visible: true })).toBe(
			'(40, 40) content-sized'
		);
	});

	it('calls a zero-size fill row its shipped size', () => {
		expect(
			widgetGeometryText({ x: 40, y: 40, width: 0, height: 0, visible: true }, FILL)
		).toBe('(40, 40) default size');
	});

	it('keeps a zero-size non-fill row content-sized when the spec is passed', () => {
		expect(
			widgetGeometryText(
				{ x: 40, y: 40, width: 0, height: 0, visible: true },
				{ ...FILL, fill: false }
			)
		).toBe('(40, 40) content-sized');
	});

	it('calls a stored-size non-resizable fill row its shipped size', () => {
		expect(
			widgetGeometryText({ x: 40, y: 40, width: 300, height: 200, visible: true }, FILL_FIXED)
		).toBe('(40, 40) default size');
	});

	it('calls a row with only a height content-sized, matching what the host applies', () => {
		// `placementFor` applies a stored size only when BOTH dimensions are
		// positive. A line that called this sized would name a width the widget
		// is not drawn at.
		expect(widgetGeometryText({ x: 40, y: 40, width: 0, height: 220, visible: true })).toBe(
			'(40, 40) content-sized'
		);
	});

	it('prints a width-only row as wide rather than content-sized', () => {
		expect(widgetGeometryText({ x: 40, y: 40, width: 300, height: 0, visible: true })).toBe(
			'(40, 40) 300 wide'
		);
	});

	it('prints the placement of a hidden widget rather than hiding the line too', () => {
		// The Show checkbox on the same row already says it is hidden; blanking
		// the geometry as well would lose where it comes back to.
		expect(widgetGeometryText({ x: 12, y: 8, width: 100, height: 50, visible: false })).toBe(
			'(12, 8) 100×50'
		);
	});
});

describe('whether another widget Configure session may be started', () => {
	const IDLE = { widgets: false };

	it('allows one when no widget config session is up', () => {
		expect(canStartConfigure(IDLE)).toBe(true);
	});

	it('refuses one while a widget config session is running', () => {
		expect(canStartConfigure({ ...IDLE, widgets: true })).toBe(false);
	});
});

describe('Boss loot placement group', () => {
	it('omits the whole group without beta', () => {
		expect(overlayGroups(NO_BETA).map((group) => group.heading))
			.toEqual(['Lab', 'Merc', 'Temple', 'Read prompt']);
	});

	it('offers independent Show rows for confirmation and anchored capture', () => {
		const boss = overlayGroups(ALL_GRANTS).find((group) => group.id === 'loot');
		expect(boss?.widgets.map((row) => [row.spec.id, row.placeable])).toEqual([
			['loot.confirmation', true], ['loot.capture', false]
		]);
	});

	it('configures the loot window rather than the boss_loot work flag', () => {
		expect(overlayGroups(ALL_GRANTS).find((group) => group.id === 'loot')?.configureModule).toBe('loot');
	});
});
