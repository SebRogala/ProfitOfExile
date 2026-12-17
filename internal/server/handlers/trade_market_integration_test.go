//go:build integration

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"profitofexile/internal/league"
	"profitofexile/internal/price/resolve"
	"profitofexile/internal/trade"
)

const tradeMarketTestGem = "Fixture Gem of Market Separation"

func TestKeepRegression_DedicationTradeMarketsStaySeparate(t *testing.T) {
	pool := offeringIntegrationPool(t)
	scope := registerOfferingLeague(t, pool, "trade-market-test")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DELETE FROM trade_lookups WHERE league = $1 AND gem = $2", scope.ID(), tradeMarketTestGem); err != nil {
			t.Errorf("delete trade market fixture rows: %v", err)
		}
	})
	upstream := http.NewServeMux()
	upstream.HandleFunc("POST /api/trade/search/{league}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":"bare-market","result":[],"total":0}`)
	})
	repo := trade.NewRepository(pool)
	router, cache := tradeMarketLookupRouter(t, scope, upstream, repo)

	ctx, cancel := context.WithCancel(context.Background())
	writer := &submitWriter{jobs: make(chan *trade.TradeLookupResult, 2), cfg: defaultSubmitWriterConfig}
	done := make(chan struct{})
	go func() {
		defer close(done)
		writer.run(ctx, repo, scope)
	}()
	t.Cleanup(func() {
		close(writer.jobs)
		cancel()
		<-done
	})
	router.HandleFunc("POST /api/trade/submit", tradeSubmitHandler(cache, scope, writer.enqueue, tradeSubmitOptions{}))

	submitted := trade.TradeLookupResult{
		League: scope.ID(), Gem: tradeMarketTestGem, Variant: "21/20c", Total: 2,
		PriceFloor: 87, FetchedAt: time.Now(),
		Listings: []trade.TradeListingDetail{
			{Price: 87, Currency: "chaos", ChaosPrice: 87, GemLevel: 21, GemQuality: 20, Corrupted: true},
			{Price: 2, Currency: "divine", ChaosPrice: 240, GemLevel: 21, GemQuality: 20, Corrupted: true},
		},
	}
	wantPrices := []resolve.Money{{Amount: 87, Currency: "chaos"}, {Amount: 2, Currency: "divine"}}
	postTradeMarket(t, router, "/api/trade/submit", submitted, http.StatusNoContent)
	stored, ok := cache.For(scope).Get(trade.CacheKey(tradeMarketTestGem, "21/20c"))
	if !ok {
		t.Fatal("submitted result missing from the exact 21/20c cache key")
	}
	assertTradeMarketResult(t, *stored, "21/20c", wantPrices)
	postTradeMarket(t, router, "/api/trade/lookup",
		tradeLookupRequest{Gem: tradeMarketTestGem, Variant: "21/20", CacheOnly: true}, http.StatusNoContent)

	bare := lookupTradeMarket(t, router, tradeLookupRequest{
		Gem: tradeMarketTestGem, Variant: "21/20", Force: true,
	})
	assertTradeMarketResult(t, bare, "21/20", nil)
	assertTradeMarketResult(t, lookupTradeMarket(t, router, tradeLookupRequest{
		Gem: tradeMarketTestGem, Variant: "21/20", CacheOnly: true,
	}), "21/20", nil)
	assertTradeMarketResult(t, lookupTradeMarket(t, router, tradeLookupRequest{
		Gem: tradeMarketTestGem, Variant: "21/20c", CacheOnly: true,
	}), "21/20c", wantPrices)

	submitted.FetchedAt = bare.FetchedAt
	postTradeMarket(t, router, "/api/trade/submit", submitted, http.StatusNoContent)

	pollCtx, stopPoll := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopPoll()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var asOf time.Time
	for {
		asOf = time.Now()
		rows, err := repo.LookupsAsOf(pollCtx, scope, asOf)
		if err != nil {
			t.Fatalf("read persisted trade markets: %v", err)
		}
		if len(rows) == 2 && rows[0].FetchedAt.Equal(rows[1].FetchedAt) {
			assertTradeMarketResult(t, rows[0], "21/20", nil)
			assertTradeMarketResult(t, rows[1], "21/20c", wantPrices)
			break
		}
		select {
		case <-pollCtx.Done():
			t.Fatalf("persisted trade markets = %+v, want both 21/20 and 21/20c at the same timestamp", rows)
		case <-ticker.C:
		}
	}
	observations, err := repo.ObservationsAsOf(pollCtx, scope, asOf)
	if err != nil {
		t.Fatalf("read trade observations: %v", err)
	}
	key := resolve.Key{League: scope.ID(), Kind: resolve.KindGem, Name: tradeMarketTestGem, Variant: "21/20"}
	corruptedKey := key
	corruptedKey.Corrupted = true
	if len(observations) != 2 || observations[0].Key != key || len(observations[0].Prices) != 0 ||
		observations[1].Key != corruptedKey || !slices.Equal(observations[1].Prices, wantPrices) {
		t.Errorf("observations = %+v, want empty %v and %v with prices %v", observations, key, corruptedKey, wantPrices)
	}
}

type tradeMarketBounds struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type tradeMarketSearchFilters struct {
	Corrupted struct {
		Option string `json:"option"`
	} `json:"corrupted"`
	Level   tradeMarketBounds  `json:"gem_level"`
	Quality *tradeMarketBounds `json:"quality"`
}

func TestKeepHappy_CorruptedTradeLookupSearchesExactVariant(t *testing.T) {
	prices := map[int]float64{0: 73, 20: 91, 23: 137}
	cases := []struct {
		variant string
		quality int
	}{
		{"21c", 0},
		{"21/0c", 0},
		{"21/20c", 20},
		{"21/23c", 23},
	}
	searches := make(chan tradeMarketSearchFilters, len(cases))
	upstream := http.NewServeMux()
	upstream.HandleFunc("POST /api/trade/search/{league}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query struct {
				Filters struct {
					Misc struct {
						Filters tradeMarketSearchFilters `json:"filters"`
					} `json:"misc_filters"`
				} `json:"filters"`
			} `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "decode search body", http.StatusBadRequest)
			return
		}
		filters := body.Query.Filters.Misc.Filters
		select {
		case searches <- filters:
		default:
			http.Error(w, "unexpected extra search", http.StatusBadRequest)
			return
		}
		if quality := filters.Quality; filters.Corrupted.Option == "true" && filters.Level == (tradeMarketBounds{21, 21}) &&
			quality != nil && quality.Min == quality.Max && prices[quality.Min] > 0 {
			fmt.Fprintf(w, `{"id":"quality-%d","result":["listing-%d"],"total":1}`, quality.Min, quality.Min)
			return
		}
		fmt.Fprint(w, `{"id":"wrong-market","result":[],"total":0}`)
	})
	for quality, price := range prices {
		upstream.HandleFunc(fmt.Sprintf("GET /api/trade/fetch/listing-%d", quality), func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"result":[{"listing":{"price":{"amount":%g,"currency":"chaos"}},"item":{"corrupted":true,"properties":[{"name":"Level","values":[["21",0]]},{"name":"Quality","values":[["+%d%%",0]]}]}}]}`,
				price, quality)
		})
	}
	router, _ := tradeMarketLookupRouter(t, league.Historical("trade-market-search-fixture"), upstream, nil)
	for _, tc := range cases {
		t.Run(tc.variant, func(t *testing.T) {
			got := lookupTradeMarket(t, router, tradeLookupRequest{Gem: tradeMarketTestGem, Variant: tc.variant})
			select {
			case filters := <-searches:
				if filters.Corrupted.Option != "true" || filters.Level != (tradeMarketBounds{21, 21}) ||
					filters.Quality == nil || *filters.Quality != (tradeMarketBounds{tc.quality, tc.quality}) {
					t.Errorf("search filters = %+v, want corrupted true, level 21, quality %d (exact bounds)", filters, tc.quality)
				}
			default:
				t.Error("cache miss sent no search request")
			}
			assertTradeMarketResult(t, got, tc.variant, []resolve.Money{{Amount: prices[tc.quality], Currency: "chaos"}})
		})
	}
}

func tradeMarketLookupRouter(t *testing.T, scope league.Scope, upstream http.Handler, repo *trade.Repository) (*http.ServeMux, *trade.TradeCache) {
	t.Helper()
	stub := httptest.NewServer(upstream)
	t.Cleanup(stub.Close)
	cfg := trade.TradeConfig{
		LeagueName: scope.ID(), CeilingFactor: 1, DefaultSearchRate: 10, DefaultFetchRate: 10, MaxQueueWait: 5 * time.Second,
	}
	client := trade.NewClient(cfg)
	client.SetBaseURL(stub.URL)
	cache := trade.NewTradeCache(10, scope)
	gate := trade.NewGate(cfg, scope, trade.NewRateLimiter(cfg), client, nil, cache, func() float64 { return 120 }, repo)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		gate.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	router := http.NewServeMux()
	router.HandleFunc("POST /api/trade/lookup", TradeLookup(gate, cache, scope, 5*time.Second, nil, nil))
	return router, cache
}

func postTradeMarket(t *testing.T, router http.Handler, path string, body any, status int) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode %s request: %v", path, err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s (%#v) returned %d, want %d: %s", path, body, w.Code, status, w.Body)
	}
	return w
}

func lookupTradeMarket(t *testing.T, router http.Handler, body tradeLookupRequest) trade.TradeLookupResult {
	t.Helper()
	w := postTradeMarket(t, router, "/api/trade/lookup", body, http.StatusOK)
	var result trade.TradeLookupResult
	if err := json.NewDecoder(w.Body).Decode(&result); err != nil {
		t.Fatalf("decode lookup for %s: %v", body.Variant, err)
	}
	return result
}

func assertTradeMarketResult(t *testing.T, got trade.TradeLookupResult, variant string, wantPrices []resolve.Money) {
	t.Helper()
	prices := make([]resolve.Money, 0, len(got.Listings))
	for _, listing := range got.Listings {
		prices = append(prices, resolve.Money{Amount: listing.Price, Currency: listing.Currency})
	}
	if got.Gem != tradeMarketTestGem || got.Variant != variant || !slices.Equal(prices, wantPrices) {
		t.Fatalf("market = %q %q with prices %v, want %q %q with prices %v",
			got.Gem, got.Variant, prices, tradeMarketTestGem, variant, wantPrices)
	}
}
