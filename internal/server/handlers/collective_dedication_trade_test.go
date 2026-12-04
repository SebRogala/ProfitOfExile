package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"profitofexile/internal/lab"
	"profitofexile/internal/trade"
)

// Dedication compare rows carry variant 21/23c while the desktop submits its
// corrupted-market lookups under the 21/23 key, and the server's own trade gate
// (which searches corrupted:false) may store under that same key. These cases
// pin which stored result a row shows, through submit and compare over HTTP.

// dedicationTradeGem is a transfigured name (" of " puts it in the transfigured
// pool); the test only needs the corpus and the cache to agree on it.
const dedicationTradeGem = "Flammability of Burning Spite"

// dedicationTradeCorpus warms the Dedication corpus the way dedicationCorpusCache
// does, holding dedicationTradeGem at 21/23c with the sparkline stage warm.
func dedicationTradeCorpus(t *testing.T) *lab.Cache {
	t.Helper()
	gems := []lab.GemPrice{
		{Name: dedicationTradeGem, Variant: "21/23c", Chaos: 300, Listings: 15, IsCorrupted: true, GemColor: "BLUE"},
	}
	analysis := lab.DedicationAnalysis{Transfigured: []lab.DedicationResult{
		{Time: time.Now(), Variant: "21/23c", Color: "BLUE", GemType: "transfigured", Mode: "safe", InputCost: 100},
	}}
	cache := lab.NewCache(dedicationScope)
	cache.For(dedicationScope).SetDedication(lab.BuildDedicationCorpus(gems, analysis))
	cache.For(dedicationScope).SetSparklinesByName(nil, map[string]map[string][]lab.SparklinePoint{
		dedicationTradeGem: {"21/23c": {{Time: time.Now().UTC().Format(time.RFC3339), Price: 300, Listings: 15}}},
	}, time.Now())
	return cache
}

func tradeResultWith(gem, variant string, floor float64, corrupted ...bool) *trade.TradeLookupResult {
	listings := make([]trade.TradeListingDetail, 0, len(corrupted))
	for i, c := range corrupted {
		p := floor + float64(i)
		listings = append(listings, trade.TradeListingDetail{Price: p, Currency: "chaos", ChaosPrice: p, GemLevel: 21, GemQuality: 23, Corrupted: c})
	}
	return &trade.TradeLookupResult{
		League: "Mirage", Gem: gem, Variant: variant, Total: len(listings),
		PriceFloor: floor, Listings: listings, FetchedAt: time.Now(),
	}
}

type tradeCompareRow struct {
	TransfiguredName string                   `json:"transfiguredName"`
	Variant          string                   `json:"variant"`
	Trade            *trade.TradeLookupResult `json:"trade"`
}

// compareRowNamed serves target and returns the row for name, failing when the
// row is absent so a missing trade is never read off a missing row.
func compareRowNamed(t *testing.T, h http.HandlerFunc, target, name string) tradeCompareRow {
	t.Helper()
	w := serveWithoutRepository(t, h, target)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var resp struct {
		Data []tradeCompareRow `json:"data"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	for _, row := range resp.Data {
		if row.TransfiguredName == name {
			return row
		}
	}
	t.Fatalf("no row for %q in %s", name, target)
	return tradeCompareRow{}
}

func dedicationCompareTarget() string {
	return "/api/analysis/compare?mode=dedication&variant=21%2F23&gems=" + url.QueryEscape(dedicationTradeGem)
}

func TestKeepRegression_DedicationCompareAttachesDesktopCorruptedTradeResult(t *testing.T) {
	tradeCache := trade.NewTradeCache(10, dedicationScope)

	body, err := json.Marshal(tradeResultWith(dedicationTradeGem, "21/23", 280, true, true))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/trade/submit", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	sw := httptest.NewRecorder()
	submitRouter(tradeCache, nil).ServeHTTP(sw, req)
	if sw.Code != http.StatusNoContent {
		t.Fatalf("submit status = %d, want 204 (body %s)", sw.Code, sw.Body.String())
	}

	row := compareRowNamed(t, CompareAnalysis(nil, dedicationTradeCorpus(t), tradeCache, dedicationScope),
		dedicationCompareTarget(), dedicationTradeGem)

	if row.Variant != "21/23c" {
		t.Errorf("row variant = %q, want 21/23c", row.Variant)
	}
	if row.Trade == nil {
		t.Fatalf("row has no trade; want the result submitted for %s 21/23", dedicationTradeGem)
	}
	if row.Trade.Gem != dedicationTradeGem || row.Trade.Variant != "21/23" || row.Trade.PriceFloor != 280 {
		t.Errorf("trade = {gem %q, variant %q, floor %v}, want {%q, 21/23, 280}",
			row.Trade.Gem, row.Trade.Variant, row.Trade.PriceFloor, dedicationTradeGem)
	}
}

// keep:critical — silent: a wrong-market (uncorrupted) price would show as the
// Dedication price, and the overlay and Comparator would trust it.
func TestKeepCritical_DedicationCompareNeverAttachesUncorruptedTradeResult(t *testing.T) {
	cases := []struct {
		name      string
		corrupted []bool
	}{
		{"server-made all uncorrupted", []bool{false, false}},
		{"mixed corrupted and uncorrupted", []bool{true, false}},
		{"no listings", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tradeCache := trade.NewTradeCache(10, dedicationScope)
			tradeCache.Set(trade.CacheKey(dedicationTradeGem, "21/23"),
				tradeResultWith(dedicationTradeGem, "21/23", 50, tc.corrupted...))

			row := compareRowNamed(t, CompareAnalysis(nil, dedicationTradeCorpus(t), tradeCache, dedicationScope),
				dedicationCompareTarget(), dedicationTradeGem)

			if row.Trade != nil {
				t.Errorf("row carries trade (floor %v, %d listings); want none for this result",
					row.Trade.PriceFloor, len(row.Trade.Listings))
			}
		})
	}
}

// keep:critical — silent: a normal-mode row losing its trade data, or picking up
// the Dedication 21/23 result instead of its own exact-variant result.
func TestKeepCritical_NormalCompareKeepsTradeEnrichment(t *testing.T) {
	tradeCache := trade.NewTradeCache(10, corpusScope)
	tradeCache.Set(trade.CacheKey(dedicationTradeGem, "21/23c"), tradeResultWith(dedicationTradeGem, "21/23c", 77, false, false))
	tradeCache.Set(trade.CacheKey(dedicationTradeGem, "21/23"), tradeResultWith(dedicationTradeGem, "21/23", 280, true, true))

	row := compareRowNamed(t, CompareAnalysis(nil, warmEmptyCorporaWithSparklines(t), tradeCache, corpusScope),
		"/api/analysis/compare?variant=21%2F23c&gems="+url.QueryEscape(dedicationTradeGem), dedicationTradeGem)

	if row.Variant != "21/23c" {
		t.Errorf("row variant = %q, want 21/23c", row.Variant)
	}
	if row.Trade == nil {
		t.Fatal("row has no trade; want the result stored under the exact 21/23c key")
	}
	if row.Trade.Variant != "21/23c" || row.Trade.PriceFloor != 77 {
		t.Errorf("trade = {variant %q, floor %v}, want the exact-key result {21/23c, 77}", row.Trade.Variant, row.Trade.PriceFloor)
	}
}
