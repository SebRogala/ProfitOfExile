package temple

import (
	"reflect"
	"regexp"
	"testing"
	"time"
)

var testTime = time.Date(2026, 9, 6, 2, 35, 27, 0, time.UTC)

func room(name string, chaos float64, listings int) Line {
	return Line{Category: RoomCategory, Time: testTime, Name: name, Chaos: chaos, Listings: listings}
}

func item(category, name string, chaos float64, listings int) Line {
	return Line{Category: category, Time: testTime, Name: name, Chaos: chaos, Divine: chaos / 400, Listings: listings}
}

func roomsByName(m Market) map[string]Room {
	out := make(map[string]Room, len(m.Rooms))
	for _, r := range m.Rooms {
		out[r.Name] = r
	}
	return out
}

func itemsByName(m Market) map[string]Item {
	out := make(map[string]Item, len(m.Items))
	for _, i := range m.Items {
		out[i.Name] = i
	}
	return out
}

func TestParseRoomName_splitsTheTierSuffixOffTheRoomLine(t *testing.T) {
	line, tier := parseRoomName("Locus of Corruption (Tier 3)")
	if line != "Locus of Corruption" || tier != 3 {
		t.Errorf("parseRoomName = (%q, %d), want (%q, %d)", line, tier, "Locus of Corruption", 3)
	}
}

func TestParseRoomName_readsAMultiDigitTier(t *testing.T) {
	// A single-digit-only parse would read "(Tier 12)" as tier 1 or as untiered.
	line, tier := parseRoomName("Hall of Mettle (Tier 12)")
	if line != "Hall of Mettle" || tier != 12 {
		t.Errorf("parseRoomName = (%q, %d), want (%q, %d)", line, tier, "Hall of Mettle", 12)
	}
}

func TestParseRoomName_untieredNameKeepsItsWholeNameAndReportsTierZero(t *testing.T) {
	// Apex of Atzoatl and the ten connector rooms have no tier. They are real
	// rooms, so they are served rather than dropped, and their line must not be
	// truncated to an empty string.
	line, tier := parseRoomName("Apex of Atzoatl")
	if line != "Apex of Atzoatl" || tier != 0 {
		t.Errorf("parseRoomName = (%q, %d), want (%q, 0)", line, tier, "Apex of Atzoatl")
	}
}

func TestBuild_untieredRoomIsServedNotDropped(t *testing.T) {
	m := Build("Allflame", []Line{
		room("Locus of Corruption (Tier 3)", 800, 2000),
		room("Apex of Atzoatl", 10, 700),
		room("Halls", 10, 700),
	}, nil, nil, 30)

	if len(m.Rooms) != 3 {
		t.Fatalf("rooms = %d, want all 3 served", len(m.Rooms))
	}
	if got := roomsByName(m)["Apex of Atzoatl"]; got.Tier != 0 || got.Line != "Apex of Atzoatl" {
		t.Errorf("Apex of Atzoatl = %+v, want tier 0 and its own name as the line", got)
	}
}

func TestBuild_floorIsTheMedianOfTheRoomLines(t *testing.T) {
	// Five lines, four of them at the base price and one far above it. The median
	// is the base price; a mean would be dragged to 168 by the outlier and would
	// then report every base line as below floor by a wide margin.
	m := Build("Allflame", []Line{
		room("A (Tier 1)", 10, 700),
		room("B (Tier 1)", 10, 700),
		room("C (Tier 2)", 10, 700),
		room("D (Tier 2)", 10, 700),
		room("Locus of Corruption (Tier 3)", 800, 2000),
	}, nil, nil, 30)

	if m.Floor != 10 {
		t.Errorf("Floor = %v, want 10 (the median room price)", m.Floor)
	}
}

// roomKey is the key Build reads a room line's trailing median under — the one
// Repository.RoomWindowMedians returns it with.
func roomKey(name string) string { return lineKey(Line{Category: RoomCategory, Name: name}) }

// floorOfTen is two base-price room lines; with one more line beside them the
// upper-middle median — the floor — is 10 whatever the third line prints.
func floorOfTen(extra Line) []Line {
	return []Line{room("A (Tier 1)", 10, 700), room("B (Tier 1)", 10, 700), extra}
}

func TestBuild_KeepHappy_roomAtExactlyOneDivinePremiumIsSellable(t *testing.T) {
	m := Build("Allflame", floorOfTen(room("Boundary (Tier 3)", 10, 700)), nil,
		map[string]float64{roomKey("Boundary (Tier 3)"): 40}, 30)

	got := roomsByName(m)["Boundary (Tier 3)"]
	if !got.AboveFloor || got.SaleDelta != 30 {
		t.Errorf("median 40, floor 10, divine 30: aboveFloor %v, saleDelta %v; want true, 30", got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_KeepCritical_subDivineNoiseReportsNoSale(t *testing.T) {
	// Wrong eligibility silently feeds a plausible sale value into valuation.
	m := Build("Allflame", floorOfTen(room("Toxic Grove (Tier 1)", 10, 700)), nil,
		map[string]float64{roomKey("Toxic Grove (Tier 1)"): 96.75}, 173.5)

	got := roomsByName(m)["Toxic Grove (Tier 1)"]
	if got.AboveFloor || got.SaleDelta != 0 {
		t.Errorf("Toxic Grove half-divine premium: aboveFloor %v, saleDelta %v; want false, 0", got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_KeepRegression_doryaniAtHighFloorRemainsSellable(t *testing.T) {
	name := "Doryani's Institute (Tier 3)"
	m := Build("Covens", []Line{room("A (Tier 1)", 125, 700), room("B (Tier 1)", 125, 700), room(name, 125, 700)}, nil,
		map[string]float64{roomKey(name): 330}, 173.5)
	got := roomsByName(m)[name]
	if m.Floor != 125 || !got.AboveFloor || got.SaleDelta != 205 {
		t.Errorf("Doryani median 330, divine 173.5: floor %v, aboveFloor %v, saleDelta %v; want 125, true, 205", m.Floor, got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_KeepCritical_unavailableDivineRateClosesEverySale(t *testing.T) {
	// An open gate without a rate silently gives valuation an unsupported sale.
	for _, rate := range []float64{0, -1} {
		m := Build("Allflame", floorOfTen(room("Locus of Corruption (Tier 3)", 1000, 700)), nil,
			map[string]float64{roomKey("Locus of Corruption (Tier 3)"): 900}, rate)
		for _, got := range m.Rooms {
			if got.AboveFloor || got.SaleDelta != 0 {
				t.Errorf("divine %v, %s: aboveFloor %v, saleDelta %v; want false, 0", rate, got.Name, got.AboveFloor, got.SaleDelta)
			}
		}
	}
}

func TestBuild_singleCheapPrintOverAFloorPricedDayIsNotASale(t *testing.T) {
	// The defect this rule fixes: Toxic Grove and friends printing 20 c once
	// against a 10 c floor while the day sat at the floor. They are noise.
	m := Build("Allflame", floorOfTen(room("Toxic Grove (Tier 3)", 20, 700)), nil,
		map[string]float64{roomKey("Toxic Grove (Tier 3)"): 10}, 30)

	got := roomsByName(m)["Toxic Grove (Tier 3)"]
	if got.AboveFloor || got.SaleDelta != 0 {
		t.Errorf("a 20 c print over a 10 c day = aboveFloor %v, saleDelta %v; want false, 0", got.AboveFloor, got.SaleDelta)
	}
	if got.Chaos != 20 {
		t.Errorf("chaos = %v, want the newest print 20 served regardless of the gate", got.Chaos)
	}
}

func TestBuild_newestPrintAboveThePremiumDoesNotOpenTheGateWhenTheMedianIsAtTheFloor(t *testing.T) {
	// A one-hour spike past the premium: the gate reads the day, not the hour.
	m := Build("Allflame", floorOfTen(room("Spike (Tier 3)", 80, 700)), nil,
		map[string]float64{roomKey("Spike (Tier 3)"): 10}, 30)

	if got := roomsByName(m)["Spike (Tier 3)"]; got.AboveFloor || got.SaleDelta != 0 {
		t.Errorf("a room printing 80 once over a 10 c day = aboveFloor %v, saleDelta %v; want false, 0", got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_saleDeltaIsTheMedianMinusTheFloor(t *testing.T) {
	// The value reads the same number the gate does, so the newest print (12,
	// here a dip) neither shrinks nor inflates the sale.
	m := Build("Allflame", floorOfTen(room("Crucible of Flame (Tier 3)", 12, 700)), nil,
		map[string]float64{roomKey("Crucible of Flame (Tier 3)"): 45}, 30)

	got := roomsByName(m)["Crucible of Flame (Tier 3)"]
	if !got.AboveFloor || got.SaleDelta != 35 {
		t.Errorf("room with a 24h median of 45 over a floor of 10 = aboveFloor %v, saleDelta %v; want true, 35 (45 - 10)", got.AboveFloor, got.SaleDelta)
	}
	if got.Chaos != 12 {
		t.Errorf("chaos = %v, want the newest print 12, not the median", got.Chaos)
	}
}

func TestBuild_roomWithNoWindowPrintsIsGatedAndValuedOnItsNewestPrint(t *testing.T) {
	// Cold start: the window holds prints for another room but none for Locus,
	// so Locus falls back to its newest print for both the gate and the value.
	m := Build("Allflame", floorOfTen(room("Locus of Corruption (Tier 3)", 853.6, 2489)), nil,
		map[string]float64{roomKey("A (Tier 1)"): 10}, 30)

	got := roomsByName(m)["Locus of Corruption (Tier 3)"]
	if !got.AboveFloor || got.SaleDelta != 843.6 {
		t.Errorf("Locus with no window prints = aboveFloor %v, saleDelta %v; want true, 843.6 (newest 853.6 - 10)", got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_roomWithNoWindowPrintsBelowThePremiumReportsNoSale(t *testing.T) {
	m := Build("Allflame", floorOfTen(room("Toxic Grove (Tier 3)", 39.9, 700)), nil, nil, 30)

	if got := roomsByName(m)["Toxic Grove (Tier 3)"]; got.AboveFloor || got.SaleDelta != 0 {
		t.Errorf("newest 39.9, floor 10, divine 30, no window: aboveFloor %v, saleDelta %v; want false, 0", got.AboveFloor, got.SaleDelta)
	}
}

func TestBuild_roomsAreSortedByNameSoThePayloadIsDeterministic(t *testing.T) {
	m := Build("Allflame", []Line{
		room("C (Tier 1)", 10, 700),
		room("A (Tier 1)", 10, 700),
		room("B (Tier 1)", 10, 700),
	}, nil, nil, 30)

	got := []string{m.Rooms[0].Name, m.Rooms[1].Name, m.Rooms[2].Name}
	want := []string{"A (Tier 1)", "B (Tier 1)", "C (Tier 1)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("room order = %v, want %v", got, want)
	}
}

func TestBuild_lowConfidenceIsRelativeToTheLinesOwnCategory(t *testing.T) {
	// Two markets of very different depth, as the real feed has them: five
	// UniqueArmour lines around 1000 listings against four UniqueJewel lines
	// around 10.
	//
	// Tempered Flesh at 100 listings is TEN TIMES its own market's median and
	// plainly confident. Pool the two categories into one median and the
	// threshold becomes 400, which flags it. Transcendent Flesh at 3 is thin
	// either way, so it is the flag firing at all; Tempered Flesh is the flag
	// firing against the right market.
	m := Build("Allflame", []Line{
		item("UniqueArmour", "Apep's Slumber", 8, 1000),
		item("UniqueArmour", "Apep's Supremacy", 51, 1000),
		item("UniqueArmour", "Architect's Hand", 75.4, 1000),
		item("UniqueArmour", "Slavedriver's Hand", 89.6, 1000),
		item("UniqueArmour", "Omeyocan", 424.3, 1000),
		item("UniqueJewel", "Tempered Flesh", 9, 100),
		item("UniqueJewel", "Tempered Mind", 1, 10),
		item("UniqueJewel", "Tempered Spirit", 1, 10),
		item("UniqueJewel", "Transcendent Flesh", 1689, 3),
	}, nil, nil, 30)

	items := itemsByName(m)
	if !items["Transcendent Flesh"].Price.LowConfidence {
		t.Errorf("Transcendent Flesh (3 of a 10 median) reported lowConfidence = false")
	}
	if items["Tempered Flesh"].Price.LowConfidence {
		t.Errorf("Tempered Flesh (100 against its own market's median of 10) reported lowConfidence = true; the threshold was pooled across categories")
	}
}

func TestBuild_lineAtExactlyFortyPercentOfTheMedianIsConfident(t *testing.T) {
	// The rule is depth < 0.4, so the boundary itself is confident. Three lines
	// give a median of 100; 40 is exactly 40% of it.
	m := Build("Allflame", []Line{
		item("UniqueJewel", "Tempered Mind", 1, 40),
		item("UniqueJewel", "Tempered Flesh", 8, 100),
		item("UniqueJewel", "Tempered Spirit", 3, 200),
	}, nil, nil, 30)

	items := itemsByName(m)
	if items["Tempered Mind"].Price.LowConfidence {
		t.Errorf("a line at exactly 40%% of the median reported lowConfidence = true; the boundary belongs to the confident side")
	}
}

func TestBuild_lineJustBelowFortyPercentOfTheMedianIsThin(t *testing.T) {
	m := Build("Allflame", []Line{
		item("UniqueJewel", "Tempered Mind", 1, 39),
		item("UniqueJewel", "Tempered Flesh", 8, 100),
		item("UniqueJewel", "Tempered Spirit", 3, 200),
	}, nil, nil, 30)

	items := itemsByName(m)
	if !items["Tempered Mind"].Price.LowConfidence {
		t.Errorf("a line at 39%% of the median reported lowConfidence = false")
	}
}

func TestBuild_thinLineIsPricedFromTheWindowMedianNotTheNewestPrint(t *testing.T) {
	newest := []Line{
		item("UniqueAccessory", "Coward's Legacy", 1689, 7),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
		item("UniqueAccessory", "Sacrificial Heart", 1, 107),
	}
	// The divine axis is deliberately NOT ordered with the chaos axis: sorted on
	// its own it medians to 5, and only the print that carries the median chaos
	// carries 3.8. That is what separates "one print, both axes" from two
	// independent medians.
	window := map[string][]WindowPrice{
		"UniqueAccessory|Coward's Legacy": {
			{Chaos: 1500, Divine: 9},
			{Chaos: 1600, Divine: 3.8},
			{Chaos: 1689, Divine: 5},
		},
	}

	got := itemsByName(Build("Allflame", newest, window, nil, 30))["Coward's Legacy"].Price
	if got.Chaos != 1600 {
		t.Errorf("chaos = %v, want the window median 1600 rather than the newest print 1689", got.Chaos)
	}
	if got.Divine != 3.8 {
		t.Errorf("divine = %v, want 3.8 — the median-chaos print's own divine, not the divine axis's separate median of 5", got.Divine)
	}
	if !got.WindowPriced || got.WindowHours != WindowHours || got.WindowSamples != 3 {
		t.Errorf("window disclosure = (priced %v, hours %d, samples %d), want (true, %d, 3)",
			got.WindowPriced, got.WindowHours, got.WindowSamples, WindowHours)
	}
	if got.Listings != 7 {
		t.Errorf("listings = %d, want the newest print's 7 — the window prices, it does not restate depth", got.Listings)
	}
}

func TestBuild_confidentLineKeepsItsNewestPrintEvenWhenAWindowIsSupplied(t *testing.T) {
	newest := []Line{
		item("UniqueAccessory", "Coward's Chains", 1, 343),
		item("UniqueAccessory", "Sacrificial Heart", 1, 300),
		item("UniqueAccessory", "Story of the Vaal", 9, 250),
	}
	window := map[string][]WindowPrice{
		"UniqueAccessory|Coward's Chains": {{Chaos: 99}, {Chaos: 99}, {Chaos: 99}},
	}

	got := itemsByName(Build("Allflame", newest, window, nil, 30))["Coward's Chains"].Price
	if got.WindowPriced {
		t.Errorf("a confident line reported windowPriced = true")
	}
	if got.Chaos != 1 {
		t.Errorf("chaos = %v, want its newest print of 1", got.Chaos)
	}
}

func TestBuild_thinLineWithNoWindowRowsKeepsItsNewestPrint(t *testing.T) {
	// A window read that came back empty must not price the item at zero.
	newest := []Line{
		item("UniqueAccessory", "Coward's Legacy", 1689, 7),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
		item("UniqueAccessory", "Sacrificial Heart", 1, 107),
	}

	got := itemsByName(Build("Allflame", newest, nil, nil, 30))["Coward's Legacy"].Price
	if got.Chaos != 1689 {
		t.Errorf("chaos = %v, want the newest print 1689 when the window read returned nothing", got.Chaos)
	}
	if got.WindowPriced {
		t.Errorf("windowPriced = true with no window rows; the row would claim a reading it does not have")
	}
	if !got.LowConfidence {
		t.Errorf("lowConfidence = false; the flag is independent of whether a window was available")
	}
}

func TestBuild_itemAbsentFromTheSnapshotIsUnpricedNotZero(t *testing.T) {
	m := Build("Allflame", []Line{item("UniqueAccessory", "Coward's Chains", 1, 343)}, nil, nil, 30)

	got := itemsByName(m)["Zerphi's Heart"]
	if !got.Unpriced {
		t.Errorf("Zerphi's Heart = %+v, want unpriced", got)
	}
	if got.Price != nil {
		t.Errorf("price = %+v, want null — zero is a real price and 'nobody is selling this' is not one", *got.Price)
	}
	if got.Category != "" {
		t.Errorf("category = %q, want empty; nothing observed the item, so nothing can say which feed serves it", got.Category)
	}
	if got.Icon == "" {
		t.Errorf("icon = %q, want the committed artwork path — an unpriced item still renders", got.Icon)
	}
}

func TestBuild_itemWithZeroListingsIsUnpriced(t *testing.T) {
	// poe.ninja keeps serving a price for a line nobody lists. That is a stale
	// estimate, not a market.
	m := Build("Allflame", []Line{
		item("UniqueAccessory", "Fate of the Vaal", 422.3, 0),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
	}, nil, nil, 30)

	got := itemsByName(m)["Fate of the Vaal"]
	if !got.Unpriced || got.Price != nil {
		t.Errorf("Fate of the Vaal = %+v, want unpriced with a null price despite the feed's 422.3", got)
	}
}

func TestBuild_servesEveryUpgradeMemberEvenWhenTheFeedIsEmpty(t *testing.T) {
	m := Build("Allflame", nil, nil, nil, 30)

	if len(m.Items) != len(ItemNames()) {
		t.Errorf("items = %d, want all %d served uniques served as unpriced", len(m.Items), len(ItemNames()))
	}
	for _, i := range m.Items {
		if !i.Unpriced {
			t.Errorf("%s reported priced from an empty snapshot", i.Name)
		}
	}
}

func TestBuild_categoriesSeenListsOnlyTheCategoriesThatStoredLines(t *testing.T) {
	m := Build("Allflame", []Line{
		room("A (Tier 1)", 10, 700),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
	}, nil, nil, 30)

	want := []string{RoomCategory, "UniqueAccessory"}
	if !reflect.DeepEqual(m.CategoriesSeen, want) {
		t.Errorf("categoriesSeen = %v, want %v — a category with no snapshot must not be claimed", m.CategoriesSeen, want)
	}
}

func TestBuild_asOfIsTheNewestTimeAcrossEveryCategory(t *testing.T) {
	older := testTime.Add(-2 * time.Hour)
	newer := testTime

	m := Build("Allflame", []Line{
		{Category: RoomCategory, Time: older, Name: "A (Tier 1)", Chaos: 10, Listings: 700},
		{Category: "UniqueAccessory", Time: newer, Name: "Coward's Chains", Chaos: 1, Listings: 343},
	}, nil, nil, 30)

	if m.AsOf == nil {
		t.Fatalf("asOf = null on a snapshot with lines")
	}
	if !m.AsOf.Equal(newer) {
		t.Errorf("asOf = %v, want the newest category's %v", m.AsOf, newer)
	}
}

func TestBuild_KeepHappy_carriesTheLeagueAndTheFloorRule(t *testing.T) {
	m := Build("Allflame", []Line{room("A (Tier 1)", 10, 700)}, nil, nil, 30)

	if m.League != "Allflame" {
		t.Errorf("league = %q, want Allflame", m.League)
	}
	if m.FloorRule != FloorRule {
		t.Errorf("floorRule = %q, want %q so the client can show the rule it is reading", m.FloorRule, FloorRule)
	}
	for _, clause := range []string{`(?i)1(?:\.0)? divine`, `(?i)24.?h.*median`, `(?i)newest print`, `(?i)(?:no 24.?h prints|cold start)`, `(?i)(?:closed|no sales|no room.*above).*without.*divine.*rate`} {
		if !regexp.MustCompile(clause).MatchString(m.FloorRule) {
			t.Errorf("floorRule %q does not express %q", m.FloorRule, clause)
		}
	}
}

func TestEmptyMarket_hasNoObservationsButKeepsTheStaticAnswer(t *testing.T) {
	m := EmptyMarket("Allflame")

	if m.AsOf != nil {
		t.Errorf("asOf = %v, want null — that is how a client tells a cold answer from a warm one", m.AsOf)
	}
	if len(m.Rooms) != 0 || len(m.Items) != 0 || len(m.CategoriesSeen) != 0 {
		t.Errorf("cold market carries observations: %d rooms, %d items, %d categories", len(m.Rooms), len(m.Items), len(m.CategoriesSeen))
	}
	if m.Rooms == nil || m.Items == nil || m.CategoriesSeen == nil {
		t.Errorf("cold market has a nil slice; it would marshal as null rather than []")
	}
	if m.League != "Allflame" || m.FloorRule != FloorRule {
		t.Errorf("cold market dropped the static answer: league %q, floorRule %q", m.League, m.FloorRule)
	}
}

func TestThinLines_namesOnlyThePricedServedLinesThatAreThin(t *testing.T) {
	newest := []Line{
		// Rooms: the shallowest is thin against the room median, and must still
		// not be window-priced.
		room("Locus of Corruption (Tier 3)", 853.6, 2489),
		room("A (Tier 1)", 10, 700),
		room("B (Tier 1)", 10, 40),
		// Items: one thin, one confident, one unpriced.
		item("UniqueAccessory", "Coward's Legacy", 1689, 7),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
		item("UniqueAccessory", "Sacrificial Heart", 1, 300),
	}

	got := ThinLines(newest)
	if len(got) != 1 {
		t.Fatalf("ThinLines = %+v, want exactly the one thin priced item line", got)
	}
	if got[0].Name != "Coward's Legacy" || got[0].Category != "UniqueAccessory" {
		t.Errorf("ThinLines[0] = %+v, want the Coward's Legacy line", got[0])
	}
}

func TestThinLines_skipsAnItemWithZeroListings(t *testing.T) {
	// A zero-listing line is unpriced, so window-pricing it would query for a
	// price nothing serves.
	newest := []Line{
		item("UniqueAccessory", "Fate of the Vaal", 422.3, 0),
		item("UniqueAccessory", "Coward's Chains", 1, 343),
		item("UniqueAccessory", "Sacrificial Heart", 1, 300),
	}

	if got := ThinLines(newest); len(got) != 0 {
		t.Errorf("ThinLines = %+v, want none", got)
	}
}

func TestPickLines_takesTheDeepestLineWhenANameIsServedTwice(t *testing.T) {
	// poe.ninja serves some names on several lines, one per base. The pick has to
	// be deterministic rather than left to map order.
	newest := []Line{
		item("UniqueAccessory", "Zerphi's Heart", 100, 10),
		item("UniqueAccessory", "Zerphi's Heart", 1273, 29),
		item("UniqueAccessory", "Sacrificial Heart", 5, 306),
	}

	got := itemsByName(Build("Allflame", newest, nil, nil, 30))["Zerphi's Heart"]
	if got.Price == nil || got.Price.Listings != 29 || got.Price.Chaos != 1273 {
		t.Errorf("Zerphi's Heart = %+v, want the deepest line (29 listings, 1273 chaos)", got.Price)
	}
}

func TestPickLines_equalListingsInOneCategoryResolveOnTheLowerNinjaID(t *testing.T) {
	// Same name, same category, same depth, and the deeper-market rule cannot
	// separate them. Row order must not decide it: NewestLines does not order
	// its rows, so a pick that fell back to position would flip the served price
	// between recomputes with no price change behind it. The higher id is listed
	// first here so "whichever came first" and "the lower id" disagree.
	newest := []Line{
		{Category: "UniqueAccessory", Time: testTime, NinjaID: 7002, Name: "Zerphi's Heart", Chaos: 1273, Listings: 29},
		{Category: "UniqueAccessory", Time: testTime, NinjaID: 7001, Name: "Zerphi's Heart", Chaos: 100, Listings: 29},
		item("UniqueAccessory", "Sacrificial Heart", 5, 306),
	}

	got := itemsByName(Build("Allflame", newest, nil, nil, 30))["Zerphi's Heart"]
	if got.Price == nil || got.Price.Chaos != 100 {
		t.Errorf("Zerphi's Heart = %+v, want the ninja_id 7001 line's 100 chaos", got.Price)
	}
}

func TestBuild_zeroMedianCategoryFlagsOnlyZeroListingRooms(t *testing.T) {
	// A zero median uses 1, matching tier.LowConfidence: zero listings fall
	// below the 0.4 threshold, while even one listing is confident.
	m := Build("Allflame", []Line{
		room("A (Tier 1)", 10, 0),
		room("B (Tier 1)", 10, 0),
		room("C (Tier 1)", 10, 0),
		room("D (Tier 1)", 10, 1),
		room("E (Tier 1)", 10, 5),
	}, nil, nil, 30)

	rooms := roomsByName(m)
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"A (Tier 1)", true},
		{"B (Tier 1)", true},
		{"C (Tier 1)", true},
		{"D (Tier 1)", false},
		{"E (Tier 1)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := rooms[tc.name]
			if !ok {
				t.Fatalf("room %q missing from market", tc.name)
			}
			if got.LowConfidence != tc.want {
				t.Errorf("%s with %d listings: lowConfidence = %v, want %v in a zero-median category", tc.name, got.Listings, got.LowConfidence, tc.want)
			}
		})
	}
}

func TestMedianOf_takesTheUpperMiddleOfAnEvenCount(t *testing.T) {
	// The convention matches tier.LowConfidence in internal/price/tier
	// so the two thin-market rules in this repository agree on "median".
	lines := []Line{room("a", 1, 0), room("b", 2, 0), room("c", 3, 0), room("d", 4, 0)}
	if got := medianOf(lines, func(l Line) float64 { return l.Chaos }); got != 3 {
		t.Errorf("medianOf = %v, want 3 (the upper middle of 1,2,3,4)", got)
	}
}

func TestMedianOf_isZeroForNoLines(t *testing.T) {
	if got := medianOf(nil, func(l Line) float64 { return l.Chaos }); got != 0 {
		t.Errorf("medianOf(nil) = %v, want 0", got)
	}
}

func TestBuild_noRoomsMeansNoFloorAndNoSales(t *testing.T) {
	// A zero floor must not make every item-only snapshot report every room-less
	// payload as above floor; there are no rooms to report on at all.
	m := Build("Allflame", []Line{item("UniqueAccessory", "Coward's Chains", 1, 343)}, nil, nil, 30)

	if m.Floor != 0 {
		t.Errorf("floor = %v, want 0 with no room lines", m.Floor)
	}
	if len(m.Rooms) != 0 {
		t.Errorf("rooms = %d, want none", len(m.Rooms))
	}
}

func TestBuild_aStoredVialLineIsNotServed(t *testing.T) {
	// 3.30 removed vials. The collector still stores the Vial feed, so its lines
	// reach Build; the served item set must leave them out.
	m := Build("Allflame", []Line{
		item("Vial", "Vial of Fate", 1, 343),
		item("UniqueAccessory", "Coward's Chains", 5, 200),
	}, nil, nil, 30)

	items := itemsByName(m)
	if _, served := items["Vial of Fate"]; served {
		t.Errorf("items carry Vial of Fate; a stored vial line must not be served")
	}
	if got := items["Coward's Chains"]; got.Unpriced || got.Price == nil || got.Price.Chaos != 5 {
		t.Errorf("Coward's Chains = %+v, want it served at its newest print of 5", got)
	}
}
