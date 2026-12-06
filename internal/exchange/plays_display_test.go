package exchange

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

// parityFixture is testdata/wire/page-parity.json: plays with the display values the
// desktop's TS helpers computed for them, and filter cases over the same plays.
// It was generated once from the TS chain (ADR-030 WI-6); the regeneration
// script is recorded in the WI-6 implementation note.
type parityFixture struct {
	DivineChaosRate float64 `json:"divineChaosRate"`
	Plays           []struct {
		Play      Play              `json:"play"`
		NonFinite map[string]string `json:"nonFinite"`
		Display   PlayDisplay       `json:"display"`
	} `json:"plays"`
}

func loadParity(t *testing.T) parityFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/wire/page-parity.json")
	if err != nil {
		t.Fatalf("read parity fixture: %v", err)
	}
	var f parityFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("decode parity fixture: %v", err)
	}
	if len(f.Plays) == 0 {
		t.Fatal("parity fixture carries no plays")
	}
	return f
}

// applyNonFinite sets the play fields JSON cannot carry (NaN, ±Inf).
func applyNonFinite(t *testing.T, p *Play, fields map[string]string) {
	t.Helper()
	for field, raw := range fields {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			t.Fatalf("nonFinite %s=%q: %v", field, raw, err)
		}
		switch field {
		case "expectedRoi":
			p.ExpectedRoi = v
		case "depth":
			p.Depth = v
		case "roi":
			p.Roi = v
		case "investment":
			p.Investment = v
		default:
			t.Fatalf("nonFinite field %q is not handled by the test", field)
		}
	}
}

func sameNum(a, b DisplayNumber) bool {
	fa, fb := float64(a), float64(b)
	if math.IsNaN(fa) || math.IsNaN(fb) {
		return math.IsNaN(fa) && math.IsNaN(fb)
	}
	return fa == fb || math.Abs(fa-fb) <= 1e-9*math.Max(math.Abs(fa), math.Abs(fb))
}

func displayDiff(got, want PlayDisplay) []string {
	var d []string
	add := func(name string, ok bool, g, w any) {
		if !ok {
			d = append(d, name+": got "+jsonOf(g)+", want "+jsonOf(w))
		}
	}
	add("units", got.Units == want.Units, got.Units, want.Units)
	add("basis", got.Basis == want.Basis, got.Basis, want.Basis)
	add("money.investment", sameNum(got.Money.Investment, want.Money.Investment), got.Money.Investment, want.Money.Investment)
	add("money.roi", sameNum(got.Money.Roi, want.Money.Roi), got.Money.Roi, want.Money.Roi)
	add("money.expectedRoi", sameNum(got.Money.ExpectedRoi, want.Money.ExpectedRoi), got.Money.ExpectedRoi, want.Money.ExpectedRoi)
	add("expectedPrinted", got.ExpectedPrinted == want.ExpectedPrinted, got.ExpectedPrinted, want.ExpectedPrinted)
	add("runInvestment", sameNum(got.RunInvestment, want.RunInvestment), got.RunInvestment, want.RunInvestment)
	add("sortKeys.expected", sameNum(got.SortKeys.Expected, want.SortKeys.Expected), got.SortKeys.Expected, want.SortKeys.Expected)
	add("sortKeys.roi", sameNum(got.SortKeys.Roi, want.SortKeys.Roi), got.SortKeys.Roi, want.SortKeys.Roi)
	add("sortKeys.fastestHours", sameNum(got.SortKeys.FastestHours, want.SortKeys.FastestHours), got.SortKeys.FastestHours, want.SortKeys.FastestHours)
	switch {
	case (got.Scale == nil) != (want.Scale == nil):
		d = append(d, "scale: got "+jsonOf(got.Scale)+", want "+jsonOf(want.Scale))
	case got.Scale != nil:
		g, w := *got.Scale, *want.Scale
		add("scale.flips", sameNum(g.Flips, w.Flips), g.Flips, w.Flips)
		add("scale.gain", sameNum(g.Gain, w.Gain), g.Gain, w.Gain)
		add("scale.investment", sameNum(g.Investment, w.Investment), g.Investment, w.Investment)
		add("scale.hours", sameNum(g.Hours, w.Hours), g.Hours, w.Hours)
	}
	return d
}

func jsonOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// TestPlayDisplay_MatchesTheParityCorpusUnderTheLotRule decorates the parity
// fixture's plays, which stay the historical TS-chain input and output, and
// compares the Go display against currentParityDisplay: the TS display for
// every field the POE-489 lot rule leaves alone, the lotParityRunCosts row
// where it changes the run cost, scale or fastest key.
func TestPlayDisplay_MatchesTheParityCorpusUnderTheLotRule(t *testing.T) {
	f := loadParity(t)
	for _, entry := range f.Plays {
		play := entry.Play
		applyNonFinite(t, &play, entry.NonFinite)
		got := Decorate(play).Display
		if got == nil {
			t.Fatalf("%s: Decorate left Display nil", play.Key)
		}
		if diff := displayDiff(*got, currentParityDisplay(play.Key, entry.Display)); len(diff) > 0 {
			t.Errorf("%s: display differs from the current parity display:\n%v", play.Key, diff)
		}
	}
}

// nullNumber is a display number JSON carries as null.
var nullNumber = DisplayNumber(math.NaN())

// nullScale is the scale of a positive expectation over a run with no
// executable lot: every count and amount is non-finite, so null.
func nullScale() *PlayScale {
	return &PlayScale{Flips: nullNumber, Gain: nullNumber, Investment: nullNumber, Hours: nullNumber}
}

// lotParityRunCost records the Go run cost and Scale where the server uses
// the posting adjustments documented in lot.go instead of the historical display.
type lotParityRunCost struct {
	key   string
	run   float64 // math.Inf(1): no executable lot
	scale *PlayScale
}

// Recent and day rows share the same feed. Each lot clears whole proceeds at
// each sale and pays its entry quote once, rounded up.
var lotParityRunCosts = []lotParityRunCost{
	// Buy 1001c and sell 1199c. One item clears and covers the target.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyCleanFlip", 1001, &PlayScale{Flips: 1, Gain: 195.5531521739132 * 1, Investment: 1001, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyCleanFlip", 1001, &PlayScale{Flips: 1, Gain: 195.5531521739132 * 1, Investment: 1001, Hours: 1}},
	// Buy 241c and sell 259c. Three one-item lots cover the target.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Maps/MapMawrBlaidd", 723, &PlayScale{Flips: 3, Gain: 38.84784779269354 * 3, Investment: 723, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Maps/MapMawrBlaidd", 723, &PlayScale{Flips: 3, Gain: 38.84784779269354 * 3, Investment: 723, Hours: 1}},
	// Buy 101c and sell 129c. Four one-item lots cover the target.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Tattoos/JourneyTattooTwoSided", 404, &PlayScale{Flips: 4, Gain: 27.380826086956503 * 4, Investment: 404, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Tattoos/JourneyTattooTwoSided", 404, &PlayScale{Flips: 4, Gain: 27.380826086956503 * 4, Investment: 404, Hours: 1}},
	// Buy at 13/24 divine and sell at 17/26. The 26-item lot costs ceil(26 × 13/24) × 200c.
	{"direct:Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Tattoos/JourneyTattoo", 3000, &PlayScale{Flips: 26, Gain: 22.170434782608687 * 26, Investment: 3000, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Tattoos/JourneyTattoo", 3000, &PlayScale{Flips: 26, Gain: 22.170434782608687 * 26, Investment: 3000, Hours: 1}},
	// Buy at 13/24 divine, sell at 129c and convert to 43/67 divine. The 67-item lot costs 37 divine.
	{"1-hop:Metadata/Items/Tattoos/JourneyTattoo|Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Currency/CurrencyRerollRare", 7400, &PlayScale{Flips: 67, Gain: 20.220826086956503 * 67, Investment: 7400, Hours: 1}},
	{"day:1-hop:Metadata/Items/Tattoos/JourneyTattoo|Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Currency/CurrencyRerollRare", 7400, &PlayScale{Flips: 67, Gain: 20.220826086956503 * 67, Investment: 7400, Hours: 1}},
	// Buy 11c and sell at 1/11 divine, converted to 199/11c. Two 11-item lots cover the target.
	{"1-hop:Metadata/Items/Threads/BreachThread|Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyModValues", 242, &PlayScale{Flips: 22, Gain: 6.913043478260871 * 22, Investment: 242, Hours: 1}},
	{"day:1-hop:Metadata/Items/Threads/BreachThread|Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyModValues", 242, &PlayScale{Flips: 22, Gain: 6.913043478260871 * 22, Investment: 242, Hours: 1}},
	// Buy at 1/19 divine and sell at 1/11. Two 11-item lots cost one divine each.
	{"direct:Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Threads/BreachThread", 400, &PlayScale{Flips: 22, Gain: 6.913043478260869 * 22, Investment: 400, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Threads/BreachThread", 400, &PlayScale{Flips: 22, Gain: 6.913043478260869 * 22, Investment: 400, Hours: 1}},
	// Buy at 1/199 divine and sell at 1/201. The lot costs two divine at the scored rate.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyModValues", 399.99999999999994, nil},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyModValues", 399.99999999999994, nil},
	// Buy and sell whole at 11c. One item forms a lot.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Threads/BreachThread", 11, nil},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Threads/BreachThread", 11, nil},
	// Buy at 1/19 divine, sell at 11c and convert to 11/201 divine. The 201-item lot costs 11 divine.
	{"1-hop:Metadata/Items/Threads/BreachThread|Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Currency/CurrencyRerollRare", 2200, nil},
	{"day:1-hop:Metadata/Items/Threads/BreachThread|Metadata/Items/Currency/CurrencyModValues|Metadata/Items/Currency/CurrencyRerollRare", 2200, nil},
	// Buy 201c and sell 259c. Two one-item lots cover the target.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyYoungRecipe", 402, &PlayScale{Flips: 2, Gain: 53.866875000000036 * 2, Investment: 402, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyYoungRecipe", 402, &PlayScale{Flips: 2, Gain: 53.866875000000036 * 2, Investment: 402, Hours: 1}},
	// Buy 487c and sell 1147c. Two one-item lots take two hours at depth one.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/DivinationCards/DivinationCardApocalypseWindow", 974, &PlayScale{Flips: 2, Gain: 91.54339193448517 * 2, Investment: 974, Hours: 2}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/DivinationCards/DivinationCardApocalypseWindow", 974, &PlayScale{Flips: 2, Gain: 91.54339193448517 * 2, Investment: 974, Hours: 2}},
	// Buy 63c and sell 259c. Six one-item lots cover the target.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Maps/MapMawrBlaiddJunkNewest", 378, &PlayScale{Flips: 6, Gain: 17.655212716222568 * 6, Investment: 378, Hours: 1}},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Maps/MapMawrBlaiddJunkNewest", 378, &PlayScale{Flips: 6, Gain: 17.655212716222568 * 6, Investment: 378, Hours: 1}},
	// A 1:1 sell adjusts to zero. A missing buy quantity also prevents a lot.
	{"direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyDivineVessel", math.Inf(1), nil},
	{"day:direct:Metadata/Items/Currency/CurrencyRerollRare|Metadata/Items/Currency/CurrencyDivineVessel", math.Inf(1), nil},
	{"synthetic:no-quantity-pair", math.Inf(1), nullScale()},
	// Journey Tattoo direct needs one 26-item lot. Expectation controls Scale
	// and depth controls hours.
	{"synthetic:expected-roi-zero", 3000, nil},
	{"synthetic:expected-roi-negative", 3000, nil},
	{"synthetic:expected-roi-nan", 3000, nil},
	{"synthetic:depth-zero", 3000, &PlayScale{Flips: 26, Gain: 22.170434782608687 * 26, Investment: 3000, Hours: nullNumber}},
	{"synthetic:depth-negative", 3000, &PlayScale{Flips: 26, Gain: 22.170434782608687 * 26, Investment: 3000, Hours: nullNumber}},
	{"synthetic:depth-tiny", 3000, &PlayScale{Flips: 26, Gain: 22.170434782608687 * 26, Investment: 3000, Hours: nullNumber}},
	{"synthetic:sim-entries-zero", 3000, nil},
	{"synthetic:expected-roi-1e-18", 3000 * math.Ceil(1e20/26), &PlayScale{Flips: 1e20, Gain: 100, Investment: DisplayNumber(3000 * math.Ceil(1e20/26)), Hours: 1e17}},
}

// currentParityDisplay is the Go display the parity play keyed key must have
// now: the historical TS display with its run cost, scale and fastest key
// replaced where lotParityRunCosts lists the play.
func currentParityDisplay(key string, historical PlayDisplay) PlayDisplay {
	for _, c := range lotParityRunCosts {
		if c.key != key {
			continue
		}
		d := historical
		d.RunInvestment = DisplayNumber(c.run)
		if math.IsInf(c.run, 0) {
			d.RunInvestment = nullNumber
		}
		d.Scale = c.scale
		d.SortKeys.FastestHours = nullNumber
		if c.scale != nil {
			d.SortKeys.FastestHours = c.scale.Hours
		}
		return d
	}
	return historical
}

// displayPlay is a positive, posting-sized play: 4 per posting, 10c in, 3c best
// case, 2c expected, depth 5/h. Its adjusted prices are 41:4 and 51:4,
// so the lot is four items at 41c.
func displayPlay() Play {
	return Play{
		Key:         "direct:test",
		Legs:        []Leg{{Action: "buy", Price: 10, PriceItemQty: 4, PriceQuoteQty: 40}, {Action: "sell", Price: 13, PriceItemQty: 4, PriceQuoteQty: 52}},
		Investment:  10,
		Roi:         3,
		ExpectedRoi: 2,
		SimEntries:  12,
		Depth:       5,
	}
}

func TestPlayDisplay_SingleBasisWithoutAQuantityPair(t *testing.T) {
	p := displayPlay()
	p.Legs[0].PriceQuoteQty = 0
	d := Decorate(p).Display
	if d.Basis != BasisSingle || d.Units != 1 || float64(d.Money.Investment) != 10 {
		t.Fatalf("got basis %q units %d investment %v, want single, 1, 10", d.Basis, d.Units, d.Money.Investment)
	}
}

func TestPlayDisplay_PostingBasisCountsTheBuyLegItemQuantity(t *testing.T) {
	d := Decorate(displayPlay()).Display
	if d.Basis != BasisPosting || d.Units != 4 || float64(d.Money.Roi) != 12 {
		t.Fatalf("got basis %q units %d roi %v, want posting, 4, 12", d.Basis, d.Units, d.Money.Roi)
	}
}

func TestPlayDisplay_NoScaleForNonPositiveExpectedRoi(t *testing.T) {
	p := displayPlay()
	p.ExpectedRoi = 0
	d := Decorate(p).Display
	if d.Scale != nil {
		t.Fatalf("scale = %s, want null", jsonOf(d.Scale))
	}
	if float64(d.RunInvestment) != 41 {
		t.Fatalf("runInvestment = %v, want one lot at 41 chaos", d.RunInvestment)
	}
}

func TestPlayDisplay_NoScaleForNaNExpectedRoi(t *testing.T) {
	p := displayPlay()
	p.ExpectedRoi = math.NaN()
	d := Decorate(p).Display
	if d.Scale != nil {
		t.Fatalf("scale = %s, want null", jsonOf(d.Scale))
	}
	if !math.IsNaN(float64(d.SortKeys.Expected)) {
		t.Fatalf("sortKeys.expected = %v, want a missing key", d.SortKeys.Expected)
	}
}

func TestPlayDisplay_NilHoursForNonPositiveDepth(t *testing.T) {
	p := displayPlay()
	p.Depth = 0
	d := Decorate(p).Display
	if d.Scale == nil || !math.IsNaN(float64(d.Scale.Hours)) || d.Scale.Flips != 52 {
		t.Fatalf("scale = %s, want flips 52 with null hours", jsonOf(d.Scale))
	}
}

func TestPlayDisplay_HugeFlipsStayExactBeyondInt64(t *testing.T) {
	p := displayPlay()
	p.ExpectedRoi = 1e-18
	p.Depth = 1
	d := Decorate(p).Display
	if d.Scale == nil || float64(d.Scale.Flips) != 1e20 || float64(d.Scale.Hours) != 1e20 || float64(d.SortKeys.FastestHours) != 1e20 {
		t.Fatalf("scale = %s, sortKeys = %s; want flips, hours and the fastest key 1e20", jsonOf(d.Scale), jsonOf(d.SortKeys))
	}
}

func TestPlayDisplay_InfiniteFlipsFromATinyExpectationAreNull(t *testing.T) {
	p := displayPlay()
	p.ExpectedRoi = math.SmallestNonzeroFloat64
	raw, err := json.Marshal(Decorate(p).Display)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back struct {
		Scale struct {
			Flips, Gain, Investment, Hours *float64
		} `json:"scale"`
		RunInvestment *float64 `json:"runInvestment"`
		SortKeys      struct {
			FastestHours *float64 `json:"fastestHours"`
		} `json:"sortKeys"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	s := back.Scale
	if s.Flips != nil || s.Gain != nil || s.Investment != nil || s.Hours != nil || back.RunInvestment != nil || back.SortKeys.FastestHours != nil {
		t.Fatalf("body %s: want the infinite scale, run investment and fastest key null", raw)
	}
}

func TestPlayDisplay_InfiniteHoursFromATinyDepthAreNull(t *testing.T) {
	p := displayPlay()
	p.Depth = math.SmallestNonzeroFloat64
	d := Decorate(p).Display
	if d.Scale == nil || d.Scale.Flips != 52 || !math.IsNaN(float64(d.Scale.Hours)) || !math.IsNaN(float64(d.SortKeys.FastestHours)) {
		t.Fatalf("scale = %s, sortKeys = %s; want flips 52, null hours and a missing fastest key", jsonOf(d.Scale), jsonOf(d.SortKeys))
	}
}

func TestPlayDisplay_ExpectedNotPrintedWithoutSimEntries(t *testing.T) {
	p := displayPlay()
	p.SimEntries = 0
	d := Decorate(p).Display
	if d.ExpectedPrinted || !math.IsNaN(float64(d.SortKeys.Expected)) {
		t.Fatalf("expectedPrinted %v, sortKeys.expected %v; want false and a missing key", d.ExpectedPrinted, d.SortKeys.Expected)
	}
}

func TestPlayDisplay_NonFiniteNumbersEncodeAsNull(t *testing.T) {
	p := displayPlay()
	p.ExpectedRoi = math.Inf(1)
	raw, err := json.Marshal(Decorate(p).Display)
	if err != nil {
		t.Fatalf("marshal display: %v", err)
	}
	var back struct {
		Money struct {
			ExpectedRoi *float64 `json:"expectedRoi"`
		} `json:"money"`
		Scale *struct{} `json:"scale"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if back.Money.ExpectedRoi != nil || back.Scale != nil {
		t.Fatalf("body %s: want money.expectedRoi and scale null", raw)
	}
}

func TestPlay_WithoutDisplayOmitsTheKey(t *testing.T) {
	raw, err := json.Marshal(displayPlay())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if _, ok := fields["display"]; ok {
		t.Fatalf("undecorated play carries a display key: %s", raw)
	}
}

// TestPageParity_CaseOrderMatchesNormalizedKeys checks the fixture against the
// API contract's sort rule: the recorded display sort key (non-finite already
// null), descending for expected/roi and ascending for fastest, null keys last,
// ties in served (fixture) order. WI-7's SQL parity test reads these orders.
func TestPageParity_CaseOrderMatchesNormalizedKeys(t *testing.T) {
	raw, err := os.ReadFile("testdata/wire/page-parity.json")
	if err != nil {
		t.Fatalf("read parity fixture: %v", err)
	}
	var f struct {
		Plays []struct {
			Play struct {
				Key string `json:"key"`
			} `json:"play"`
			Display PlayDisplay `json:"display"`
		} `json:"plays"`
		Cases []struct {
			Name        string              `json:"name"`
			Params      map[string][]string `json:"params"`
			OrderedKeys []string            `json:"orderedKeys"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("decode parity fixture: %v", err)
	}
	rank := map[string]int{}
	keys := map[string]PlaySortKeys{}
	for i, p := range f.Plays {
		rank[p.Play.Key] = i
		keys[p.Play.Key] = p.Display.SortKeys
	}
	for _, c := range f.Cases {
		sortBy := SortExpected
		if s := c.Params["sort"]; len(s) > 0 {
			sortBy = PlaysSort(s[0])
		}
		key := func(k string) float64 {
			switch sortBy {
			case SortRoi:
				return float64(keys[k].Roi)
			case SortFastest:
				return float64(keys[k].FastestHours)
			}
			return float64(keys[k].Expected)
		}
		want := append([]string(nil), c.OrderedKeys...)
		sort.SliceStable(want, func(i, j int) bool {
			a, b := key(want[i]), key(want[j])
			an, bn := math.IsNaN(a), math.IsNaN(b)
			switch {
			case an != bn:
				return bn
			case !an && a != b:
				if sortBy == SortFastest {
					return a < b
				}
				return a > b
			}
			return rank[want[i]] < rank[want[j]]
		})
		if !reflect.DeepEqual(want, c.OrderedKeys) {
			t.Errorf("case %q: orderedKeys\n got %v\nwant %v", c.Name, c.OrderedKeys, want)
		}
	}
}

// lotLeg is one leg of a synthetic lot play: its action, entry/sell quote, feed
// pair q:i and tick step 1/n (n 0 is a tick of 0).
type lotLeg struct {
	action string
	quote  string
	q, i   int64
	n      int64
}

// lotPlay builds a play from its legs the way evaluate prices one: Price is the
// pair q/i, Investment is the entry's undercut price Price*(1+Tick) valued at
// entryRate chaos per quote unit.
func lotPlay(mode Mode, entryRate, expectedRoi, depth float64, legs ...lotLeg) Play {
	p := Play{Key: "lot:" + string(mode), Mode: mode, ExpectedRoi: expectedRoi, SimEntries: 12, Depth: depth}
	for _, l := range legs {
		leg := Leg{Action: l.action, Item: lotDirectID, Quote: l.quote, PriceItemQty: l.i, PriceQuoteQty: l.q}
		if l.i != 0 {
			leg.Price = float64(l.q) / float64(l.i)
		}
		if l.n != 0 {
			leg.Tick = 1 / float64(l.n)
		}
		p.Legs = append(p.Legs, leg)
	}
	p.Investment = p.Legs[0].Price * (1 + p.Legs[0].Tick) * entryRate
	return p
}

// keep:critical — silent: every row is a run cost the budget filter compares
// and the display prints as "N c in". An understated or diverging number is a
// plausible value the player's max-run-cost filter trusts, admitting a run the
// player cannot execute within the budget.
func TestKeepCritical_LotRunCostBoundaries(t *testing.T) {
	buy := func(quote string, q, i, n int64) lotLeg { return lotLeg{"buy", quote, q, i, n} }
	sell := func(quote string, q, i, n int64) lotLeg { return lotLeg{"sell", quote, q, i, n} }
	inf := math.Inf(1)
	for _, tc := range []struct {
		name string
		play Play
		// run is the stored raw run cost (+Inf kept); scale is nil when no
		// positive finite expectation scales the run.
		run   float64
		scale *PlayScale
	}{
		{
			// Both postings adjust to 6:2. One item clears at 3c.
			name: "tick zero still adjusts each posting",
			play: lotPlay(ModeDirect, 1, 0, 10, buy(ChaosID, 5, 2, 0), sell(ChaosID, 7, 2, 0)),
			run:  3,
		},
		{
			// Sell at 1113c for one item. The 10:4 entry rounds up to 3c.
			name: "fractional entry of a one-item lot rounds up",
			play: lotPlay(ModeDirect, 1, -1, 10, buy(ChaosID, 9, 4, 1114), sell(ChaosID, 1114, 1, 1114)),
			run:  3,
		},
		{
			// Sell at 9:2. Entry for the two-item lot rounds once to
			// ceil(2 × 10/4) = 5c.
			name: "entry rounds up once per lot not per item",
			play: lotPlay(ModeDirect, 1, 0, 10, buy(ChaosID, 9, 4, 120), sell(ChaosID, 10, 2, 120)),
			run:  5,
		},
		{
			// Sell at 7/3 divine and convert at 529/3c, for 3703/9c
			// per item. The nine-item lot costs 9 × 11c.
			name: "conversion proceeds enlarge the lot",
			play: lotPlay(ModeOneHop, 1, 0, 10, buy(ChaosID, 10, 1, 10), sell(DivineID, 8, 3, 8), sell(ChaosID, 530, 3, 530)),
			run:  99,
		},
		{
			// A 13:0 pair names no item quantity: no lot can be formed.
			name:  "zero item quantity has no executable lot",
			play:  lotPlay(ModeDirect, 1, 20, 10, buy(ChaosID, 13, 0, 25), sell(ChaosID, 17, 25, 25)),
			run:   inf,
			scale: nullScale(),
		},
		{
			// A 1:1 sell adjusts to zero proceeds.
			name: "a sell worth nothing has no executable lot",
			play: lotPlay(ModeDirect, 1, -1, 10, buy(ChaosID, 1, 35, 1), sell(ChaosID, 1, 1, 1)),
			run:  inf,
		},
		{
			// An infinite expectation runs one two-item lot at 5c.
			name: "a non-finite expectation runs one lot",
			play: lotPlay(ModeDirect, 1, inf, 10, buy(ChaosID, 9, 4, 120), sell(ChaosID, 10, 2, 120)),
			run:  5,
		},
		{
			// Selling at 26:7 takes lots of seven. Twenty flips to reach
			// 100c at 5c each round up to 21, at 158c per item.
			name:  "flips beyond one lot take whole lots",
			play:  lotPlay(ModeOneHop, 1, 5, 10, buy(ChaosID, 157, 1, 1114), sell(DivineID, 27, 7, 24), sell(ChaosID, 176, 1, 176)),
			run:   3318,
			scale: &PlayScale{Flips: 21, Gain: 105, Investment: 3318, Hours: 3},
		},
		{
			// Sell at 26 divine. One item costs 25 divine at the scored
			// hour's 176c per divine.
			name: "a divine entry is valued at its scored hour's rate",
			play: lotPlay(ModeDirect, 176, 0, 10, buy(DivineID, 24, 1, 24), sell(DivineID, 27, 1, 24)),
			run:  4400,
		},
		{
			// At E = 1e-18, one-item lots cost 97c each. There are 1e20
			// flips and hours at depth one, finite beyond int64.
			name:  "an enormous flip count stays finite",
			play:  lotPlay(ModeDirect, 1, 1e-18, 1, buy(ChaosID, 96, 1, 120), sell(ChaosID, 130, 1, 120)),
			run:   97 * 1e20,
			scale: &PlayScale{Flips: 1e20, Gain: 100, Investment: 97 * 1e20, Hours: 1e20},
		},
		{
			// 100/5e-324 overflows: infinitely many flips cost +Inf, all null.
			name:  "an infinite flip count is null",
			play:  lotPlay(ModeDirect, 1, math.SmallestNonzeroFloat64, 1, buy(ChaosID, 96, 1, 120), sell(ChaosID, 130, 1, 120)),
			run:   inf,
			scale: nullScale(),
		},
		{
			// Buy at 11c and sell at 12c. The adjusted buy agrees with
			// Investment, so 50 single-item lots cost 550c.
			name:  "a whole one-item lot keeps investment times flips",
			play:  lotPlay(ModeDirect, 1, 2, 5, buy(ChaosID, 10, 1, 10), sell(ChaosID, 13, 1, 10)),
			run:   550,
			scale: &PlayScale{Flips: 50, Gain: 100, Investment: 550, Hours: 10},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := rawRunInvestment(tc.play)
			if math.IsInf(tc.run, 1) {
				if !math.IsInf(raw, 1) {
					t.Errorf("stored run cost = %v, want +Inf so every ceiling excludes it", raw)
				}
			} else if !sameNum(DisplayNumber(raw), DisplayNumber(tc.run)) {
				t.Errorf("stored run cost = %v, want %v", raw, tc.run)
			}

			d := Decorate(tc.play).Display
			wantRun := DisplayNumber(tc.run)
			if math.IsInf(tc.run, 0) {
				wantRun = nullNumber
			}
			if !sameNum(d.RunInvestment, wantRun) {
				t.Errorf("display runInvestment = %v, want %v", d.RunInvestment, wantRun)
			}
			switch {
			case (d.Scale == nil) != (tc.scale == nil):
				t.Errorf("scale = %s, want %s", jsonOf(d.Scale), jsonOf(tc.scale))
			case d.Scale != nil:
				g, w := *d.Scale, *tc.scale
				if !sameNum(g.Flips, w.Flips) || !sameNum(g.Gain, w.Gain) || !sameNum(g.Investment, w.Investment) || !sameNum(g.Hours, w.Hours) {
					t.Errorf("scale = flips %v gain %v investment %v hours %v, want %v %v %v %v",
						g.Flips, g.Gain, g.Investment, g.Hours, w.Flips, w.Gain, w.Investment, w.Hours)
				}
			}
		})
	}
}
