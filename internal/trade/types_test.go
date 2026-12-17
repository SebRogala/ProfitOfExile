package trade

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"profitofexile/internal/league"
)

type tradePriceVector struct {
	Name        string               `json:"name"`
	DivineRate  float64              `json:"divineRate"`
	Listings    []TradeListingDetail `json:"listings"`
	MedianTop3  float64              `json:"medianTop3"`
	MedianTop10 float64              `json:"medianTop10"`
}

func readTradePriceVectors(t *testing.T) []tradePriceVector {
	t.Helper()
	data, err := os.ReadFile("testdata/trade-price-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []tradePriceVector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	return vectors
}

type tradeURLVector struct {
	Name          string `json:"name"`
	League        string `json:"league"`
	QueryID       string `json:"queryId"`
	TradeURL      string `json:"tradeUrl"`
	APISearchPath string `json:"apiSearchPath"`
}

func readTradeURLVectors(t *testing.T) []tradeURLVector {
	t.Helper()
	data, err := os.ReadFile("testdata/trade-url-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []tradeURLVector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	return vectors
}

func TestKeepHappy_BuildResultTradeURLMatchesSharedVectors(t *testing.T) {
	vectors := readTradeURLVectors(t)
	if len(vectors) == 0 {
		t.Fatal("no trade URL vectors")
	}
	for _, vector := range vectors {
		t.Run(vector.Name, func(t *testing.T) {
			result := BuildResult("Arc", "20/20", vector.League, SearchResponse{QueryID: vector.QueryID}, nil, SellerCounts{}, 0)
			if result.TradeURL != vector.TradeURL {
				t.Errorf("TradeURL = %q, want %q", result.TradeURL, vector.TradeURL)
			}
		})
	}
}

func TestBuildResult_TradePriceVectors(t *testing.T) {
	for _, vector := range readTradePriceVectors(t) {
		t.Run(vector.Name, func(t *testing.T) {
			result := BuildResult("Arc", "20/20", "Test", SearchResponse{}, vector.Listings, SellerCounts{}, vector.DivineRate)
			if result.MedianTop3 != vector.MedianTop3 {
				t.Errorf("MedianTop3 = %v, want %v", result.MedianTop3, vector.MedianTop3)
			}
		})
	}
}

func TestBuildResult_MedianTop10Unchanged(t *testing.T) {
	for _, vector := range readTradePriceVectors(t) {
		t.Run(vector.Name, func(t *testing.T) {
			result := BuildResult("Arc", "20/20", "Test", SearchResponse{}, vector.Listings, SellerCounts{}, vector.DivineRate)
			if result.MedianTop10 != vector.MedianTop10 {
				t.Errorf("MedianTop10 = %v, want %v", result.MedianTop10, vector.MedianTop10)
			}
		})
	}
}

func TestKeepRegression_BuildResultExcludesUnconvertiblePrices(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Minute)
	stale := now.Add(-12 * time.Hour)
	type prices struct {
		floor, ceiling, spread, medianTop3, medianTop10 float64
	}
	for _, tc := range []struct {
		name        string
		listings    []TradeListingDetail
		divineRate  float64
		order       []int
		chaosPrices []float64
		prices      prices
		staleness   string
		outlier     bool
		topSeller   int
	}{
		{
			name: "divine without a rate",
			listings: []TradeListingDetail{
				{Price: 1, Currency: "divine", IndexedAt: stale},
				{Price: 1, Currency: "divine", IndexedAt: stale},
				{Price: 1.2, Currency: "divine", IndexedAt: stale},
				{Price: 180, Currency: "chaos", IndexedAt: fresh},
				{Price: 190, Currency: "chaos", IndexedAt: fresh},
			},
			order:       []int{0, 1, 2, 3, 4},
			chaosPrices: []float64{0, 0, 0, 180, 190},
			prices:      prices{180, 190, 10, 185, 185},
			staleness:   "STALE",
			topSeller:   2,
		},
		{
			name: "exalted with a positive divine rate",
			listings: []TradeListingDetail{
				{Price: 2, Currency: "exalted", IndexedAt: stale},
				{Price: 50, Currency: "chaos", IndexedAt: fresh},
			},
			divineRate:  200,
			order:       []int{0, 1},
			chaosPrices: []float64{0, 50},
			prices:      prices{50, 50, 0, 50, 50},
			staleness:   "STALE",
		},
		{
			name: "only one convertible price",
			listings: []TradeListingDetail{
				{Price: 10, Currency: "chaos", IndexedAt: fresh},
				{Price: 5, Currency: "exalted", IndexedAt: fresh},
				{Price: 1, Currency: "divine", IndexedAt: stale},
			},
			order:       []int{2, 1, 0},
			chaosPrices: []float64{0, 0, 10},
			prices:      prices{10, 10, 0, 10, 10},
			staleness:   "STALE",
		},
		{
			name: "divine with a rate joins the median",
			listings: []TradeListingDetail{
				{Price: 1, Currency: "divine", IndexedAt: fresh},
				{Price: 240, Currency: "chaos", IndexedAt: fresh},
				{Price: 260, Currency: "chaos", IndexedAt: fresh},
				{Price: 400, Currency: "chaos", IndexedAt: fresh},
			},
			divineRate:  200,
			order:       []int{0, 1, 2, 3},
			chaosPrices: []float64{200, 240, 260, 400},
			prices:      prices{200, 400, 200, 240, 250},
			staleness:   "FRESH",
		},
		{
			name: "all prices unconvertible",
			listings: []TradeListingDetail{
				{Price: 20, Currency: "exalted", IndexedAt: stale},
				{Price: 1, Currency: "divine", IndexedAt: fresh},
				{Price: 25, Currency: "exalted", IndexedAt: stale},
			},
			order:       []int{1, 0, 2},
			chaosPrices: []float64{0, 0, 0},
			staleness:   "FRESH",
		},
		{
			name: "exalted is excluded from the outlier signal",
			listings: []TradeListingDetail{
				{Price: 2, Currency: "exalted", IndexedAt: fresh},
				{Price: 50, Currency: "chaos", IndexedAt: fresh},
				{Price: 60, Currency: "chaos", IndexedAt: fresh},
			},
			order:       []int{0, 1, 2},
			chaosPrices: []float64{0, 50, 60},
			prices:      prices{50, 60, 10, 55, 55},
			staleness:   "FRESH",
		},
		{
			name:        "low chaos price remains an outlier",
			listings:    chaosListings(2, 50, 60),
			order:       []int{0, 1, 2},
			chaosPrices: []float64{2, 50, 60},
			prices:      prices{2, 60, 58, 50, 50},
			staleness:   "STALE",
			outlier:     true,
		},
		{
			name:        "zero chaos price is convertible",
			listings:    chaosListings(0, 50, 60),
			order:       []int{0, 1, 2},
			chaosPrices: []float64{0, 50, 60},
			prices:      prices{0, 60, 60, 50, 50},
			staleness:   "STALE",
			outlier:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sellers := SellerCounts{Unique: len(tc.listings) - max(0, tc.topSeller-1), TopListings: max(1, tc.topSeller)}
			result := BuildResult("Arc", "20/20", "Test", SearchResponse{Total: 42}, slices.Clone(tc.listings), sellers, tc.divineRate)
			got := prices{result.PriceFloor, result.PriceCeiling, result.PriceSpread, result.MedianTop3, result.MedianTop10}
			if got != tc.prices {
				t.Errorf("price aggregates = %+v, want %+v", got, tc.prices)
			}
			wantSignals := TradeSignals{
				SellerConcentration: "THIN",
				CheapestStaleness:   tc.staleness,
				PriceOutlier:        tc.outlier,
				UniqueAccounts:      sellers.Unique,
				TopSellerListings:   sellers.TopListings,
			}
			if result.Signals != wantSignals {
				t.Errorf("signals = %+v, want %+v", result.Signals, wantSignals)
			}
			if result.Total != 42 || len(result.Listings) != len(tc.order) {
				t.Fatalf("total = %d, fetched = %d, want 42 and %d", result.Total, len(result.Listings), len(tc.order))
			}
			for i, source := range tc.order {
				want := tc.listings[source]
				want.ChaosPrice = tc.chaosPrices[i]
				if got := result.Listings[i]; got != want {
					t.Errorf("listing %d = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func TestBuildResult_JSONIncludesTradePrice(t *testing.T) {
	result := BuildResult("Arc", "20/20", "Test", SearchResponse{}, []TradeListingDetail{
		{Price: 40, Currency: "chaos"},
		{Price: 50, Currency: "chaos"},
		{Price: 55, Currency: "chaos"},
		{Price: 60, Currency: "chaos"},
		{Price: 70, Currency: "chaos"},
	}, SellerCounts{}, 0)
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	var price float64
	if value, ok := fields["medianTop3"]; !ok {
		t.Fatal("JSON is missing medianTop3")
	} else if err := json.Unmarshal(value, &price); err != nil {
		t.Fatal(err)
	}
	if price != 50 {
		t.Errorf("JSON medianTop3 = %v, want 50", price)
	}
}

func TestBuildResultCarriesLeague(t *testing.T) {
	for _, queryID := range []string{"", "query"} {
		t.Run(queryID, func(t *testing.T) {
			result := BuildResult("Arc", "20/20", "New League", SearchResponse{QueryID: queryID}, nil, SellerCounts{}, 0)
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			if fields["league"] != "New League" {
				t.Fatalf("serialized league = %v, want New League", fields["league"])
			}
		})
	}
}

var quoteNow = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

func chaosListings(prices ...float64) []TradeListingDetail {
	out := make([]TradeListingDetail, len(prices))
	for i, p := range prices {
		out[i] = TradeListingDetail{Price: p, Currency: "chaos", ChaosPrice: p}
	}
	return out
}

func TestUsableQuote_ThreeChaosListingsPriceAtTheMedianTop3(t *testing.T) {
	r := BuildResult("g", "v", "L", SearchResponse{}, chaosListings(400, 412, 500, 900), SellerCounts{}, 0)
	r.FetchedAt = quoteNow.Add(-time.Hour)

	q := UsableQuote(r, quoteNow)

	if q.Chaos == nil || *q.Chaos != 412 {
		t.Fatalf("chaos = %v, want 412", q.Chaos)
	}
	if q.LowConfidence || q.Listings != 4 {
		t.Errorf("lowConfidence=%v listings=%d, want false, 4", q.LowConfidence, q.Listings)
	}
}

func TestUsableQuote_FewerThanThreeListingsKeepThePriceAsLowConfidence(t *testing.T) {
	r := BuildResult("g", "v", "L", SearchResponse{}, chaosListings(90, 100), SellerCounts{}, 0)
	r.FetchedAt = quoteNow

	q := UsableQuote(r, quoteNow)

	if q.Chaos == nil || *q.Chaos != 95 || !q.LowConfidence {
		t.Fatalf("quote = %+v (chaos %v), want 95 low confidence", q, q.Chaos)
	}
}

func TestUsableQuote_ExactlyTwentyFourHoursOldIsUsable(t *testing.T) {
	r := BuildResult("g", "v", "L", SearchResponse{}, chaosListings(5, 5, 5), SellerCounts{}, 0)
	r.FetchedAt = quoteNow.Add(-UsableQuoteMaxAge)

	if q := UsableQuote(r, quoteNow); q.Chaos == nil {
		t.Fatal("chaos = nil at exactly 24 h, want usable")
	}
}

func TestUsableQuote_OlderThanTwentyFourHoursHasNoPriceButKeepsFetchedAt(t *testing.T) {
	r := BuildResult("g", "v", "L", SearchResponse{}, chaosListings(5, 5, 5), SellerCounts{}, 0)
	r.FetchedAt = quoteNow.Add(-UsableQuoteMaxAge - time.Second)

	q := UsableQuote(r, quoteNow)

	if q.Chaos != nil {
		t.Errorf("chaos = %v, want nil", *q.Chaos)
	}
	if q.FetchedAt == nil || !q.FetchedAt.Equal(r.FetchedAt) {
		t.Errorf("fetchedAt = %v, want %v", q.FetchedAt, r.FetchedAt)
	}
}

func TestUsableQuote_EmptyResultHasNoPriceButKeepsFetchedAt(t *testing.T) {
	r := BuildResult("g", "v", "L", SearchResponse{}, nil, SellerCounts{}, 0)
	r.FetchedAt = quoteNow

	q := UsableQuote(r, quoteNow)

	if q.Chaos != nil || q.FetchedAt == nil || q.Listings != 0 {
		t.Fatalf("quote = %+v, want chaos nil, fetchedAt kept, 0 listings", q)
	}
}

func TestUsableQuote_NoObservationHasNoPriceAndNoFetchedAt(t *testing.T) {
	q := UsableQuote(nil, quoteNow)

	if q.Chaos != nil || q.FetchedAt != nil {
		t.Fatalf("quote = %+v, want all null", q)
	}
}

func TestUsableQuote_DivineListingWithoutARateIsUnusable(t *testing.T) {
	listings := []TradeListingDetail{{Price: 5, Currency: "divine"}, {Price: 5, Currency: "divine"}, {Price: 6, Currency: "divine"}}
	c := NewTradeCache(10, league.Historical("Test"))
	r := BuildResult("g", "v", "Test", SearchResponse{}, listings, SellerCounts{}, 0)
	r.FetchedAt = quoteNow
	c.Set("k", r)
	cached, _ := c.Get("k")

	q := UsableQuote(cached, quoteNow)

	if q.Chaos != nil {
		t.Fatalf("chaos = %v, want nil: a divine price without a rate is not chaos", *q.Chaos)
	}
}

func TestUsableQuote_DivineListingWithARateIsUsable(t *testing.T) {
	listings := []TradeListingDetail{{Price: 2, Currency: "divine"}, {Price: 400, Currency: "chaos"}, {Price: 500, Currency: "chaos"}}
	r := BuildResult("g", "v", "L", SearchResponse{}, listings, SellerCounts{}, 200)
	r.FetchedAt = quoteNow

	q := UsableQuote(r, quoteNow)

	if q.Chaos == nil || *q.Chaos != 400 {
		t.Fatalf("chaos = %v, want 400 (median of 400, 400, 500)", q.Chaos)
	}
}

func TestUsableQuote_MixedChaosAndDivineWithoutARateIsUnusable(t *testing.T) {
	listings := []TradeListingDetail{{Price: 100, Currency: "chaos"}, {Price: 110, Currency: "chaos"}, {Price: 1, Currency: "divine"}}
	r := BuildResult("g", "v", "L", SearchResponse{}, listings, SellerCounts{}, 0)
	r.FetchedAt = quoteNow

	if q := UsableQuote(r, quoteNow); q.Chaos != nil {
		t.Fatalf("chaos = %v, want nil", *q.Chaos)
	}
}

func TestUsableQuote_OtherCurrencyListingIsUnusable(t *testing.T) {
	listings := []TradeListingDetail{{Price: 100, Currency: "chaos"}, {Price: 110, Currency: "chaos"}, {Price: 3, Currency: "exalted"}}
	r := BuildResult("g", "v", "L", SearchResponse{}, listings, SellerCounts{}, 200)
	r.FetchedAt = quoteNow

	if q := UsableQuote(r, quoteNow); q.Chaos != nil {
		t.Fatalf("chaos = %v, want nil", *q.Chaos)
	}
}

type tradeSignalVector struct {
	Name                string    `json:"name"`
	UniqueAccounts      int       `json:"uniqueAccounts"`
	TopSellerListings   int       `json:"topSellerListings"`
	CheapestAgeMinutes  int       `json:"cheapestAgeMinutes"`
	ChaosPrices         []float64 `json:"chaosPrices"`
	SellerConcentration string    `json:"sellerConcentration"`
	CheapestStaleness   string    `json:"cheapestStaleness"`
	PriceOutlier        bool      `json:"priceOutlier"`
}

func TestKeepHappy_ComputeSignalsMatchesSharedSignalVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/trade-signal-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []tradeSignalVector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Name, func(t *testing.T) {
			now := time.Now()
			listings := make([]TradeListingDetail, len(vector.ChaosPrices))
			for i, price := range vector.ChaosPrices {
				listings[i] = TradeListingDetail{ChaosPrice: price, IndexedAt: now}
			}
			wantUnique, wantTop := 0, 0
			if len(listings) > 0 {
				listings[0].IndexedAt = now.Add(-time.Duration(vector.CheapestAgeMinutes) * time.Minute)
				wantUnique, wantTop = vector.UniqueAccounts, vector.TopSellerListings
			}
			got := ComputeSignals(listings, SellerCounts{Unique: vector.UniqueAccounts, TopListings: vector.TopSellerListings})
			want := TradeSignals{
				SellerConcentration: vector.SellerConcentration,
				CheapestStaleness:   vector.CheapestStaleness,
				PriceOutlier:        vector.PriceOutlier,
				UniqueAccounts:      wantUnique,
				TopSellerListings:   wantTop,
			}
			if got != want {
				t.Errorf("ComputeSignals = %+v, want %+v", got, want)
			}
		})
	}
}
