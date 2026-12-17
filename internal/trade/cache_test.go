package trade

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"profitofexile/internal/league"
)

func makeResult(gem, variant string) *TradeLookupResult {
	return &TradeLookupResult{
		Gem:       gem,
		Variant:   variant,
		Total:     42,
		FetchedAt: time.Now(),
	}
}

func TestCache_SetGet(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))
	r := makeResult("Empower Support", "4/20")

	c.Set("empower|4/20", r)
	got, ok := c.Get("empower|4/20")

	if !ok {
		t.Fatal("expected cache hit, got miss")
	}
	if got.Gem != "Empower Support" {
		t.Errorf("Gem = %q, want %q", got.Gem, "Empower Support")
	}
	if got.Variant != "4/20" {
		t.Errorf("Variant = %q, want %q", got.Variant, "4/20")
	}
	if got.Total != 42 {
		t.Errorf("Total = %d, want 42", got.Total)
	}
}

func TestCache_Miss(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))

	got, ok := c.Get("nonexistent")
	if ok {
		t.Fatal("expected cache miss, got hit")
	}
	if got != nil {
		t.Errorf("expected nil result on miss, got %v", got)
	}
}

func TestCache_WarmDerivesTradePriceFromNormalizedListings(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Test"))
	c.Warm([]TradeLookupResult{{
		Gem:         "Arc",
		Variant:     "20/20",
		DivinePrice: 200,
		Listings: []TradeListingDetail{
			{Price: 1, Currency: "divine", ChaosPrice: 200},
			{Price: 50, Currency: "chaos", ChaosPrice: 50},
			{Price: 40, Currency: "chaos", ChaosPrice: 40},
			{Price: 55, Currency: "chaos", ChaosPrice: 55},
			{Price: 60, Currency: "chaos", ChaosPrice: 60},
		},
	}})
	got, ok := c.Get(CacheKey("Arc", "20/20"))
	if !ok {
		t.Fatal("expected warmed lookup")
	}
	if got.MedianTop3 != 50 {
		t.Errorf("warmed MedianTop3 = %v, want 50", got.MedianTop3)
	}
}

func TestCache_WarmPreservesLookupTimestamp(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Test"))
	fetchedAt := time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)
	c.Warm([]TradeLookupResult{{Gem: "Arc", Variant: "20/20", FetchedAt: fetchedAt}})
	got, ok := c.Get(CacheKey("Arc", "20/20"))
	if !ok {
		t.Fatal("expected warmed lookup")
	}
	if !got.FetchedAt.Equal(fetchedAt) {
		t.Errorf("warmed FetchedAt = %v, want %v", got.FetchedAt, fetchedAt)
	}
}

func TestCache_SetDerivesTradePriceFromNormalizedListings(t *testing.T) {
	for _, tc := range []struct {
		name       string
		medianTop3 float64
	}{
		{name: "missing field"},
		{name: "incorrect supplied field", medianTop3: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewTradeCache(10, league.Historical("Test"))
			key := CacheKey("Arc", "20/20")
			c.Set(key, &TradeLookupResult{
				Gem:         "Arc",
				Variant:     "20/20",
				DivinePrice: 200,
				MedianTop3:  tc.medianTop3,
				Listings: []TradeListingDetail{
					{Price: 1, Currency: "divine", ChaosPrice: 200},
					{Price: 50, Currency: "chaos", ChaosPrice: 50},
					{Price: 40, Currency: "chaos", ChaosPrice: 40},
					{Price: 55, Currency: "chaos", ChaosPrice: 55},
					{Price: 60, Currency: "chaos", ChaosPrice: 60},
				},
			})
			got, ok := c.Get(key)
			if !ok {
				t.Fatal("expected cached lookup")
			}
			if got.MedianTop3 != 50 {
				t.Errorf("cached MedianTop3 = %v, want 50", got.MedianTop3)
			}
		})
	}
}

func TestKeepRegression_CacheExcludesUnconvertiblePrices(t *testing.T) {
	for _, tc := range []struct {
		name            string
		listings        []TradeListingDetail
		warm            bool
		incomingOutlier bool
		divineRate      float64
		median          float64
		outlier         bool
	}{
		{
			name: "insert ignores legacy native amounts",
			listings: []TradeListingDetail{
				{Price: 2, Currency: "exalted", ChaosPrice: 2},
				{Price: 1, Currency: "divine", ChaosPrice: 1},
				{Price: 50, Currency: "chaos", ChaosPrice: 50},
				{Price: 60, Currency: "chaos", ChaosPrice: 60},
			},
			median: 55,
		},
		{
			name: "warm discards an outlier flag from an unconvertible listing",
			listings: []TradeListingDetail{
				{Price: 40, Currency: "exalted", ChaosPrice: 0},
				{Price: 50, Currency: "chaos", ChaosPrice: 50},
				{Price: 60, Currency: "chaos", ChaosPrice: 60},
			},
			warm:            true,
			incomingOutlier: true,
			median:          55,
		},
		{
			name:     "insert detects a genuine outlier",
			listings: chaosListings(2, 50, 60),
			median:   50,
			outlier:  true,
		},
		{
			name: "insert includes divine at the recorded rate",
			listings: []TradeListingDetail{
				{Price: 1, Currency: "divine", ChaosPrice: 200},
				{Price: 240, Currency: "chaos", ChaosPrice: 240},
				{Price: 260, Currency: "chaos", ChaosPrice: 260},
			},
			divineRate: 200,
			median:     240,
		},
		{
			name: "warm clears prices and outlier when none convert",
			listings: []TradeListingDetail{
				{Price: 1, Currency: "divine", ChaosPrice: 1},
			},
			warm:            true,
			incomingOutlier: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := NewTradeCache(10, league.Historical("Test"))
			lookup := TradeLookupResult{
				Gem:         "Arc",
				Variant:     "20/20",
				DivinePrice: tc.divineRate,
				Listings:    tc.listings,
				Signals: TradeSignals{
					SellerConcentration: "THIN",
					CheapestStaleness:   "STALE",
					UniqueAccounts:      len(tc.listings),
					TopSellerListings:   1,
					PriceOutlier:        tc.incomingOutlier,
				},
			}
			key := CacheKey(lookup.Gem, lookup.Variant)
			wantSignals := lookup.Signals
			wantSignals.PriceOutlier = tc.outlier
			if tc.warm {
				cache.Warm([]TradeLookupResult{lookup})
			} else {
				cache.Set(key, &lookup)
			}
			got, ok := cache.Get(key)
			if !ok {
				t.Fatal("expected cached lookup")
			}
			if got.MedianTop3 != tc.median {
				t.Errorf("cached MedianTop3 = %v, want %v", got.MedianTop3, tc.median)
			}
			if got.Signals != wantSignals {
				t.Errorf("cached signals = %+v, want %+v", got.Signals, wantSignals)
			}
			if lookup.MedianTop3 != 0 || lookup.Signals.PriceOutlier != tc.incomingOutlier {
				t.Errorf("cache changed input median or outlier: median = %v, outlier = %t", lookup.MedianTop3, lookup.Signals.PriceOutlier)
			}
		})
	}
}

func TestCache_Eviction(t *testing.T) {
	c := NewTradeCache(3, league.Historical("Mirage"))

	c.Set("a", makeResult("a", "1"))
	c.Set("b", makeResult("b", "1"))
	c.Set("c", makeResult("c", "1"))
	// Cache is full. Inserting "d" should evict "a" (oldest).
	c.Set("d", makeResult("d", "1"))

	if _, ok := c.Get("a"); ok {
		t.Error("expected 'a' to be evicted, but it was found")
	}
	for _, key := range []string{"b", "c", "d"} {
		if _, ok := c.Get(key); !ok {
			t.Errorf("expected %q to be present, got miss", key)
		}
	}
	if c.Len() != 3 {
		t.Errorf("Len() = %d, want 3", c.Len())
	}
}

func TestCache_LRUPromotion(t *testing.T) {
	c := NewTradeCache(3, league.Historical("Mirage"))

	c.Set("a", makeResult("a", "1"))
	c.Set("b", makeResult("b", "1"))
	c.Set("c", makeResult("c", "1"))

	// Access "a" to promote it — now order is [b, c, a].
	c.Get("a")

	// Insert "d" — should evict "b" (now the oldest), not "a".
	c.Set("d", makeResult("d", "1"))

	if _, ok := c.Get("b"); ok {
		t.Error("expected 'b' to be evicted after 'a' was promoted, but it was found")
	}
	if _, ok := c.Get("a"); !ok {
		t.Error("expected 'a' to survive after promotion, got miss")
	}
	for _, key := range []string{"c", "d"} {
		if _, ok := c.Get(key); !ok {
			t.Errorf("expected %q to be present, got miss", key)
		}
	}
}

func TestCache_Update(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))

	c.Set("k", makeResult("old", "1"))
	c.Set("k", makeResult("new", "1"))

	got, ok := c.Get("k")
	if !ok {
		t.Fatal("expected cache hit after update, got miss")
	}
	if got.Gem != "new" {
		t.Errorf("Gem = %q, want %q (latest value)", got.Gem, "new")
	}
	if c.Len() != 1 {
		t.Errorf("Len() = %d, want 1 (no duplicate entries)", c.Len())
	}
}

func TestCache_Delete(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))

	c.Set("k", makeResult("x", "1"))
	c.Delete("k")

	if _, ok := c.Get("k"); ok {
		t.Error("expected miss after delete, got hit")
	}
	if c.Len() != 0 {
		t.Errorf("Len() = %d, want 0 after delete", c.Len())
	}

	// Delete of nonexistent key should be a no-op.
	c.Delete("nonexistent")
}

func TestCache_GetSnapshot(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))

	r1 := makeResult("Spark of Nova", "20/20")
	r2 := makeResult("Cleave of Rage", "20/20")
	r3 := makeResult("Ice Shot of Frost", "1/20")

	c.Set(CacheKey("Spark of Nova", "20/20"), r1)
	c.Set(CacheKey("Cleave of Rage", "20/20"), r2)
	c.Set(CacheKey("Ice Shot of Frost", "1/20"), r3)

	snap := c.GetSnapshot()

	// Snapshot should contain all 3 entries.
	if len(snap) != 3 {
		t.Fatalf("GetSnapshot() returned %d entries, want 3", len(snap))
	}

	// Verify specific entries are accessible by key.
	if got, ok := snap[CacheKey("Spark of Nova", "20/20")]; !ok {
		t.Error("snapshot missing Spark of Nova")
	} else if got.Gem != "Spark of Nova" {
		t.Errorf("Spark Gem = %q, want %q", got.Gem, "Spark of Nova")
	}

	if got, ok := snap[CacheKey("Cleave of Rage", "20/20")]; !ok {
		t.Error("snapshot missing Cleave of Rage")
	} else if got.Gem != "Cleave of Rage" {
		t.Errorf("Cleave Gem = %q, want %q", got.Gem, "Cleave of Rage")
	}

	if got, ok := snap[CacheKey("Ice Shot of Frost", "1/20")]; !ok {
		t.Error("snapshot missing Ice Shot of Frost")
	} else if got.Variant != "1/20" {
		t.Errorf("Ice Shot Variant = %q, want %q", got.Variant, "1/20")
	}
}

func TestCache_GetSnapshot_Empty(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))

	snap := c.GetSnapshot()

	if snap == nil {
		t.Fatal("GetSnapshot() returned nil, want non-nil empty map")
	}
	if len(snap) != 0 {
		t.Errorf("GetSnapshot() returned %d entries, want 0", len(snap))
	}
}

func TestCache_GetSnapshot_DoesNotPromote(t *testing.T) {
	c := NewTradeCache(3, league.Historical("Mirage"))

	c.Set("a", makeResult("a", "1"))
	c.Set("b", makeResult("b", "1"))
	c.Set("c", makeResult("c", "1"))

	// Take a snapshot — this should NOT promote "a".
	_ = c.GetSnapshot()

	// Insert "d" — should evict "a" (still the oldest since snapshot didn't promote).
	c.Set("d", makeResult("d", "1"))

	if _, ok := c.Get("a"); ok {
		t.Error("expected 'a' to be evicted (GetSnapshot should not promote), but it was found")
	}
	// "b", "c", "d" should survive.
	for _, key := range []string{"b", "c", "d"} {
		if _, ok := c.Get(key); !ok {
			t.Errorf("expected %q to be present, got miss", key)
		}
	}
}

func TestCache_ConcurrentAccess(t *testing.T) {
	c := NewTradeCache(50, league.Historical("Mirage"))
	var wg sync.WaitGroup

	// Spawn writers.
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			key := fmt.Sprintf("gem-%d", n)
			c.Set(key, makeResult(key, "1"))
		}(i)
	}

	// Spawn readers.
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			key := fmt.Sprintf("gem-%d", n)
			c.Get(key)
		}(i)
	}

	// Spawn deleters.
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			key := fmt.Sprintf("gem-%d", n)
			c.Delete(key)
		}(i)
	}

	wg.Wait()

	// If we got here without a race detector complaint, concurrency is safe.
	if c.Len() > 50 {
		t.Errorf("Len() = %d, exceeds maxSize 50", c.Len())
	}
}

// requirePanic fails the test unless fn panics — used to assert the cache
// rejects access under a foreign league.
func requirePanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("expected a panic (foreign-league access), got none")
		}
	}()
	fn()
}

// Reading the cache under its owning league returns the stored lookup — For is
// transparent for the league the cache is bound to.
func TestCache_For_OwningLeagueRoundTrips(t *testing.T) {
	scope := league.Historical("LeagueA")
	c := NewTradeCache(10, scope)

	key := CacheKey("Spark of Nova", "20/20")
	c.For(scope).Set(key, makeResult("Spark of Nova", "20/20"))

	got, ok := c.For(scope).Get(key)
	if !ok || got == nil || got.Gem != "Spark of Nova" {
		t.Fatalf("owning-league read: got %+v ok=%v, want the stored lookup", got, ok)
	}
}

// The tenancy gate: a trade cache warmed under one league must not serve those
// lookups under another league's scope. Removing the scope check in For makes
// this Get return LeagueA's entry instead of panicking, so this test fails.
func TestCache_For_RejectsForeignLeague(t *testing.T) {
	owner := league.Historical("LeagueA")
	other := league.Historical("LeagueB")

	c := NewTradeCache(10, owner)
	key := CacheKey("Spark of Nova", "20/20")
	c.For(owner).Set(key, makeResult("Spark of Nova", "20/20"))

	requirePanic(t, func() {
		_, _ = c.For(other).Get(key)
	})
}

func TestCache_FailureDelayExpiresAtRetryDeadline(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	key := CacheKey("Arc", "20/20")
	c.Set(key, &TradeLookupResult{Gem: "Arc", Variant: "20/20", FetchedAt: now.Add(-time.Hour)})
	deadline := now.Add(5 * time.Minute)
	c.RecordFailure(key, deadline)
	now = deadline.Add(-time.Nanosecond)
	if got, ok := c.OldestStale(time.Minute, nil); ok {
		t.Fatalf("stale key before retry deadline=%q, want none", got)
	}
	now = deadline
	if got, ok := c.OldestStale(time.Minute, nil); !ok || got != key {
		t.Fatalf("stale key at retry deadline=%q found=%v, want Arc", got, ok)
	}
}

func TestCache_SuccessfulReplacementClearsFailureDelay(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	key := CacheKey("Arc", "20/20")
	c.Set(key, &TradeLookupResult{FetchedAt: now.Add(-2 * time.Hour)})
	c.RecordFailure(key, now.Add(time.Hour))
	// A valid replacement may itself be old (e.g. a contributed lookup). Its
	// own age controls eligibility, independent of the previous request failure.
	c.Set(key, &TradeLookupResult{FetchedAt: now.Add(-time.Hour)})
	if got, ok := c.OldestStale(time.Minute, nil); !ok || got != key {
		t.Fatalf("replacement stale key=%q found=%v, want Arc with failure delay cleared", got, ok)
	}
}

func TestCache_FailureDelayIsPerVariant(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	failed, other := CacheKey("Arc", "20/20"), CacheKey("Arc", "1/0")
	c.Set(failed, &TradeLookupResult{FetchedAt: now.Add(-2 * time.Hour)})
	c.Set(other, &TradeLookupResult{FetchedAt: now.Add(-time.Hour)})
	c.RecordFailure(failed, now.Add(time.Hour))
	if got, ok := c.OldestStale(time.Minute, nil); !ok || got != other {
		t.Fatalf("stale key=%q found=%v, want unaffected Arc 1/0", got, ok)
	}
}

func TestCache_FailureWithoutPreviousLookupDoesNotCreateMarketCheck(t *testing.T) {
	c := NewTradeCache(10, league.Historical("Mirage"))
	key := CacheKey("Arc", "20/20")
	c.RecordFailure(key, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC))
	if got, ok := c.Get(key); ok || got != nil || c.Len() != 0 {
		t.Fatalf("failure created a checked market result: %+v found=%v", got, ok)
	}
}

func fixedTargetResult(gem string) *TradeLookupResult {
	return makeResult(gem, FixedTargetVariantFont)
}

func TestCache_EvictionKeepsFixedTargetsAndEvictsOldestOrdinary(t *testing.T) {
	c := NewTradeCache(3, league.Historical("Mirage"))
	lens := CacheKey(FixedTargetLens60Outcome, FixedTargetVariantFont)
	support := CacheKey(FixedTargetLens60Feeder, FixedTargetVariantFont)
	c.Set(lens, fixedTargetResult(FixedTargetLens60Outcome))
	c.Set(support, fixedTargetResult(FixedTargetLens60Feeder))
	c.Set("Arc|20/20", makeResult("Arc", "20/20"))
	c.Set("Spark|20/20", makeResult("Spark", "20/20"))
	c.Set("Frostbolt|20/20", makeResult("Frostbolt", "20/20"))

	for _, key := range []string{lens, support, "Frostbolt|20/20"} {
		if _, ok := c.Get(key); !ok {
			t.Errorf("%s evicted, want kept", key)
		}
	}
	for _, key := range []string{"Arc|20/20", "Spark|20/20"} {
		if _, ok := c.Get(key); ok {
			t.Errorf("%s kept, want the oldest ordinary entries evicted", key)
		}
	}
	if c.Len() != 3 {
		t.Errorf("Len = %d, want capacity 3", c.Len())
	}
}

func TestCache_CapacityOneKeepsBothFixedTargets(t *testing.T) {
	c := NewTradeCache(1, league.Historical("Mirage"))
	lens := CacheKey(FixedTargetLens60Outcome, FixedTargetVariantFont)
	support := CacheKey(FixedTargetLens60Feeder, FixedTargetVariantFont)
	c.Set(lens, fixedTargetResult(FixedTargetLens60Outcome))
	c.Set(support, fixedTargetResult(FixedTargetLens60Feeder))
	c.Set("Arc|20/20", makeResult("Arc", "20/20"))
	c.Set("Spark|20/20", makeResult("Spark", "20/20"))

	for _, key := range []string{lens, support, "Spark|20/20"} {
		if _, ok := c.Get(key); !ok {
			t.Errorf("%s evicted, want kept", key)
		}
	}
	if _, ok := c.Get("Arc|20/20"); ok {
		t.Error("older ordinary entry kept past capacity")
	}
	if c.Len() != 3 {
		t.Errorf("Len = %d, want capacity 1 plus the two fixed targets", c.Len())
	}
}
