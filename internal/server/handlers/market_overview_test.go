package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"profitofexile/internal/lab"
	"profitofexile/internal/league"
)

func TestKeepRegressionMarketOverviewOmitsDeltas(t *testing.T) {
	scope := league.Historical("Probe League")
	cache := lab.NewCache(scope)
	cache.For(scope).SetGemFeatures([]lab.GemFeature{{Chaos: 42, Listings: 17}})
	cache.For(scope).SetOfferingTiming(json.RawMessage(`[]`))

	req := httptest.NewRequest(http.MethodGet, "/api/analysis/market-overview", nil)
	rec := httptest.NewRecorder()
	MarketOverview(cache, unusableRepo(), nil, scope).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var overview map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&overview); err != nil {
		t.Fatalf("decode market overview: %v", err)
	}

	if got := overview["avgTransPrice"]; got != float64(42) {
		t.Errorf("avgTransPrice = %v, want 42", got)
	}
	if got := overview["avgBaseListings"]; got != float64(17) {
		t.Errorf("avgBaseListings = %v, want 17", got)
	}
	for _, key := range []string{"avgTransPriceDelta", "avgBaseListingsDelta"} {
		if got, exists := overview[key]; exists {
			t.Errorf("market overview contains %s = %v, want key absent", key, got)
		}
	}
}
