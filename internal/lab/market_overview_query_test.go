package lab_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"profitofexile/internal/exchange"
	"profitofexile/internal/lab"
	"profitofexile/internal/league"
	"profitofexile/internal/server/handlers"
)

func TestKeepRegressionMarketOverviewSnapshotJSON(t *testing.T) {
	const golden = `{
		"avgTransPrice": 6,
		"avgBaseListings": 3,
		"activeGems": 4,
		"mostVolatileColor": %q,
		"mostVolatileCV": %d,
		"mostStableColor": %q,
		"mostStableCV": 2,
		"temporalMode": "hourly",
		"divineRate": 200,
		"sellConfidenceSpread": {"SAFE": 2, "FAIR": 0, "RISKY": 1, "OTHER": 1},
		"signalDistribution": {"STABLE": 2, "UNCERTAIN": 0, "HERD": 1, "DUMPING": 0, "TRAP": 0, "OTHER": 1},
		"offerings": [{"name": "Sample Offering", "fragmentId": "sample-offering", "currentPrice": 12.5}]
	}`

	for _, tc := range []struct {
		name       string
		redCV      float64
		volatile   string
		volatileCV int
		stable     string
	}{
		{name: "distinct rounded CVs", redCV: 3.2, volatile: "RED", volatileCV: 3, stable: "BLUE"},
		{name: "tied rounded CVs", redCV: 2.49, volatile: "BLUE", volatileCV: 2, stable: "RED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantJSON := fmt.Sprintf(golden, tc.volatile, tc.volatileCV, tc.stable)
			var want any
			if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
				t.Fatalf("decode golden JSON: %v", err)
			}

			scope := league.Historical("Example League")
			cache := lab.NewCache(scope)
			scoped := cache.For(scope)
			scoped.SetGemFeatures([]lab.GemFeature{
				{GemColor: "RED", CV: tc.redCV, Chaos: 7, Listings: 3},
				{GemColor: "BLUE", CV: 1.1, Chaos: 1, Listings: 1},
				{GemColor: "BLUE", CV: 3.4, Chaos: 4, Listings: 2},
				{CV: 100, Chaos: 11, Listings: 4},
			})
			scoped.SetGemSignals([]lab.GemSignal{
				{SellConfidence: "SAFE", Signal: "STABLE"},
				{SellConfidence: "SAFE", Signal: "STABLE"},
				{SellConfidence: "RISKY"},
				{Signal: "HERD"},
				{SellConfidence: "OTHER", Signal: "OTHER"},
			})
			scoped.SetMarketContext(&lab.MarketContext{TemporalMode: "hourly"})
			scoped.SetOfferingTiming(json.RawMessage(
				`[{"name":"Sample Offering","fragmentId":"sample-offering","currentPrice":12.5}]`))

			rateCache := exchange.NewCache()
			hour := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			rateCache.Set(exchange.DefaultHorizon, exchange.Result{
				From: hour, To: hour.Add(time.Hour), Hours: 1, DivineChaosRate: 199.6,
			})
			rate := exchange.NewDivineRateReader(rateCache, nil)

			req := httptest.NewRequest(http.MethodGet, "/api/analysis/market-overview", nil)
			rec := httptest.NewRecorder()
			handlers.MarketOverview(cache, nil, rate, scope).ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			var got any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode market overview: %v; body: %s", err, rec.Body.String())
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("market overview JSON mismatch\ngot:  %s\nwant: %s", rec.Body.String(), wantJSON)
			}
		})
	}
}
