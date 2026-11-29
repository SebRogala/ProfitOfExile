package trade

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Priority controls queue ordering in the Gate.
type Priority int

const (
	PriorityHigh Priority = iota // interactive lookups
	PriorityLow                  // background scans
)

// TradeConfig holds all tunables for the trade subsystem.
type TradeConfig struct {
	Enabled           bool
	LeagueName        string
	CeilingFactor     float64       // fraction of reported rate limits to use (default: 0.65)
	LatencyPadding    time.Duration // added to rate limit windows for desync safety (default: 1s)
	DefaultSearchRate int           // conservative search req budget before real headers (default: 1 req/5s)
	DefaultFetchRate  int           // conservative fetch req budget before real headers (default: 1 req/2s)
	MaxQueueWait      time.Duration // max time a request can sit in queue before error (default: 30s)
	CacheMaxEntries   int           // LRU cache capacity (default: 200)
	SyncWaitBudget    time.Duration // max time handler blocks for fast-path response (default: 500ms)
}

// GateRequest is submitted by the HTTP handler into the Gate's priority queue.
type GateRequest struct {
	Gem     string
	Variant string
	// FixedTarget selects the registry query named by Gem/Variant instead of
	// a gem search; an identity outside the registry is rejected unsent.
	FixedTarget bool
	RequestID   string
	Priority    Priority
	SubmittedAt time.Time
	Result      chan *GateResponse
}

// GateResponse carries the lookup result (or error) back to the handler.
type GateResponse struct {
	Data  *TradeLookupResult
	Error error
}

// TradeLookupResult is the API response for a single gem+variant trade lookup.
type TradeLookupResult struct {
	League       string               `json:"league,omitempty"`
	Gem          string               `json:"gem"`
	Variant      string               `json:"variant"`
	Total        int                  `json:"total"`
	PriceFloor   float64              `json:"priceFloor"`
	PriceCeiling float64              `json:"priceCeiling"`
	PriceSpread  float64              `json:"priceSpread"`
	MedianTop3   float64              `json:"medianTop3"`
	MedianTop10  float64              `json:"medianTop10"`
	Listings     []TradeListingDetail `json:"listings"`
	Signals      TradeSignals         `json:"signals"`
	DivinePrice  float64              `json:"divinePrice"` // divine→chaos rate used for normalization
	TradeURL     string               `json:"tradeUrl"`    // link to trade site results page
	FetchedAt    time.Time            `json:"fetchedAt"`
}

// TradeListingDetail holds one trade listing from the GGG fetch response.
type TradeListingDetail struct {
	Price      float64   `json:"price"`
	Currency   string    `json:"currency"`
	ChaosPrice float64   `json:"chaosPrice"` // normalized to chaos using divine rate
	IndexedAt  time.Time `json:"indexedAt"`
	GemLevel   int       `json:"gemLevel"`
	GemQuality int       `json:"gemQuality"`
	Corrupted  bool      `json:"corrupted"`
}

// TradeSignals are derived market health indicators computed from the top listings.
type TradeSignals struct {
	SellerConcentration string `json:"sellerConcentration"` // NORMAL, CONCENTRATED, THIN, MONOPOLY
	CheapestStaleness   string `json:"cheapestStaleness"`   // FRESH, AGING, STALE
	PriceOutlier        bool   `json:"priceOutlier"`        // cheapest < 50% of median top 10
	UniqueAccounts      int    `json:"uniqueAccounts"`      // distinct sellers in top 10
	TopSellerListings   int    `json:"topSellerListings"`   // listings of the busiest seller in top 10; 0 = not recorded
}

// SellerCounts summarises the sellers of one fetched listing sample without
// keeping their names. TopListings 0 means the count was not recorded
// (stored rows and desktop builds from before it existed).
type SellerCounts struct {
	Unique      int
	TopListings int
}

// ClassifySellerConcentration reads the seller spread of a listing sample.
// MONOPOLY: one seller holds more than half of the listings, and at least two.
// Otherwise by distinct sellers: NORMAL (8+), CONCENTRATED (5-7), THIN (<5).
// An unrecorded TopListings is replaced by the fewest listings the busiest of
// Unique sellers can hold, ceil(listings/Unique), so one seller with several
// listings still reads as MONOPOLY.
func ClassifySellerConcentration(listingCount int, sellers SellerCounts) string {
	if listingCount == 0 {
		return "NORMAL"
	}
	top := sellers.TopListings
	if sellers.Unique > 0 {
		top = max(top, (listingCount+sellers.Unique-1)/sellers.Unique)
	}
	switch {
	case top >= 2 && 2*top > listingCount:
		return "MONOPOLY"
	case sellers.Unique >= 8:
		return "NORMAL"
	case sellers.Unique >= 5:
		return "CONCENTRATED"
	default:
		return "THIN"
	}
}

// SearchResponse is the parsed result of a GGG trade search call.
type SearchResponse struct {
	QueryID string
	IDs     []string
	Total   int
}

// CacheKey returns the canonical cache/dedup key for a gem+variant pair.
func CacheKey(gem, variant string) string {
	return gem + "|" + variant
}

// ParseCacheKey splits a cache key back into gem and variant.
func ParseCacheKey(key string) (gem, variant string) {
	parts := strings.SplitN(key, "|", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return key, ""
}

// ComputeSignals derives market health signals from the top listings and the
// seller counts among them (seller names are never kept).
func ComputeSignals(listings []TradeListingDetail, sellers SellerCounts) TradeSignals {
	if len(listings) == 0 {
		return TradeSignals{
			SellerConcentration: "NORMAL",
			CheapestStaleness:   "FRESH",
			PriceOutlier:        false,
			UniqueAccounts:      0,
		}
	}

	concentration := ClassifySellerConcentration(len(listings), sellers)

	// Cheapest listing staleness (listings are assumed price-sorted asc).
	age := time.Since(listings[0].IndexedAt)
	var staleness string
	switch {
	case age < time.Hour:
		staleness = "FRESH"
	case age < 6*time.Hour:
		staleness = "AGING"
	default:
		staleness = "STALE"
	}

	// Price outlier: cheapest < 50% of median of top 10 (using normalized chaos prices).
	median := medianChaosPrice(listings)
	outlier := listings[0].ChaosPrice < median*0.5

	return TradeSignals{
		SellerConcentration: concentration,
		CheapestStaleness:   staleness,
		PriceOutlier:        outlier,
		UniqueAccounts:      sellers.Unique,
		TopSellerListings:   sellers.TopListings,
	}
}

// BuildResult assembles a TradeLookupResult from raw search + fetch data.
// NormalizeToChaos converts a listing price to chaos using the divine rate.
// Handles "divine" currency; everything else assumed to be chaos-equivalent.
func NormalizeToChaos(price float64, currency string, divineRate float64) float64 {
	if currency == "divine" && divineRate > 0 {
		return math.Round(price*divineRate*10) / 10 // round to 1 decimal
	}
	return price
}

// tradePriceListingCount follows the normative trade price definition in
// docs/TRADE-LIFECYCLE.md#trade-price-definition (POE-302).
const tradePriceListingCount = 3

func BuildResult(gem, variant, league string, sr SearchResponse, listings []TradeListingDetail, sellers SellerCounts, divineRate float64) *TradeLookupResult {
	// Normalize all listing prices to chaos.
	for i := range listings {
		listings[i].ChaosPrice = NormalizeToChaos(listings[i].Price, listings[i].Currency, divineRate)
	}

	// Re-sort by chaos price (divine listings may have shifted position).
	sort.Slice(listings, func(i, j int) bool {
		return listings[i].ChaosPrice < listings[j].ChaosPrice
	})

	tradeURL := ""
	if sr.QueryID != "" && league != "" {
		tradeURL = TradeSearchURL(league) + "/" + sr.QueryID
	}

	result := &TradeLookupResult{
		League:      league,
		Gem:         gem,
		Variant:     variant,
		Total:       sr.Total,
		Listings:    listings,
		DivinePrice: divineRate,
		TradeURL:    tradeURL,
		FetchedAt:   time.Now(),
	}

	if len(listings) > 0 {
		result.PriceFloor = listings[0].ChaosPrice

		ceiling := listings[0].ChaosPrice
		for _, l := range listings {
			if l.ChaosPrice > ceiling {
				ceiling = l.ChaosPrice
			}
		}
		result.PriceCeiling = ceiling
		result.PriceSpread = ceiling - listings[0].ChaosPrice
		result.MedianTop3 = medianTop3ChaosPrice(listings)
		result.MedianTop10 = medianChaosPrice(listings)
	}

	result.Signals = ComputeSignals(listings, sellers)

	return result
}

func medianTop3ChaosPrice(listings []TradeListingDetail) float64 {
	cheapest := append([]TradeListingDetail(nil), listings...)
	sort.SliceStable(cheapest, func(i, j int) bool {
		return cheapest[i].ChaosPrice < cheapest[j].ChaosPrice
	})
	return medianChaosPrice(cheapest[:min(len(cheapest), tradePriceListingCount)])
}

// medianPrice returns the median price from a slice of listings.
func medianChaosPrice(listings []TradeListingDetail) float64 {
	if len(listings) == 0 {
		return 0
	}

	prices := make([]float64, len(listings))
	for i, l := range listings {
		prices[i] = l.ChaosPrice
	}
	sort.Float64s(prices)

	n := len(prices)
	if n%2 == 0 {
		return math.Round(((prices[n/2-1]+prices[n/2])/2)*100) / 100
	}
	return prices[n/2]
}

// UsableQuoteMaxAge is how old a quote may be and still price a craft
// (ADR-027 D3, 24 h usability).
const UsableQuoteMaxAge = 24 * time.Hour

// usableQuoteConfidentListings is the listing count below which a usable quote
// is low confidence (ADR-027 amendment N=3).
const usableQuoteConfidentListings = 3

// Quote is a trade observation judged for pricing (POE-329 D3). Chaos is nil
// when the observation is missing, empty, older than UsableQuoteMaxAge or holds
// a listing that cannot be converted to chaos; FetchedAt is nil only when no
// check exists.
type Quote struct {
	Chaos         *float64   `json:"chaos"`
	Listings      int        `json:"listings"`
	FetchedAt     *time.Time `json:"fetchedAt"`
	LowConfidence bool       `json:"lowConfidence"`
}

// UsableQuote applies the usable-quote rule to result at now. It reads the
// listings and DivinePrice rather than trusting MedianTop3 alone, because
// TradeCache.Set re-derives MedianTop3 from the raw listings.
func UsableQuote(result *TradeLookupResult, now time.Time) Quote {
	if result == nil {
		return Quote{}
	}
	fetchedAt := result.FetchedAt
	q := Quote{Listings: len(result.Listings), FetchedAt: &fetchedAt}
	if len(result.Listings) == 0 || now.Sub(result.FetchedAt) > UsableQuoteMaxAge {
		return q
	}
	for _, l := range result.Listings {
		switch {
		case l.Currency == "chaos":
		case l.Currency == "divine" && result.DivinePrice > 0:
		default:
			return q
		}
	}
	chaos := result.MedianTop3
	q.Chaos = &chaos
	q.LowConfidence = len(result.Listings) < usableQuoteConfidentListings
	return q
}
