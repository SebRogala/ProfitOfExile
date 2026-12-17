package trade

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"profitofexile/internal/league"
)

// TradeCache is a concurrency-safe LRU cache for trade lookup results.
// All operations acquire a write lock because even Get promotes the
// accessed entry (LRU touch), so sync.RWMutex would not help.
//
// A TradeCache is bound to exactly one league for its whole lifetime. scope is
// set at construction and never changes (scope is process-fixed until POE-121).
// Every access must go through For, which rejects use under any other league so
// a warm cache cannot serve one league's lookups under another league's scope.
type TradeCache struct {
	scope   league.Scope
	mu      sync.Mutex
	entries map[string]*cacheEntry
	order   []string // LRU order: oldest at [0], newest at end
	maxSize int
	now     func() time.Time
}

type cacheEntry struct {
	Result     *TradeLookupResult
	retryAfter time.Time
}

// NewTradeCache creates an LRU cache that evicts the least-recently-used
// entry once maxSize is reached. The cache is bound to scope and serves and
// stores only this league's lookups for its lifetime.
func NewTradeCache(maxSize int, scope league.Scope) *TradeCache {
	return &TradeCache{
		scope:   scope,
		entries: make(map[string]*cacheEntry, maxSize),
		order:   make([]string, 0, maxSize),
		maxSize: maxSize,
		now:     time.Now,
	}
}

// For returns the cache for access under scope. The cache is bound to a single
// league (scope is process-fixed until POE-121), so a read or write under any
// other league is a tenancy violation and a programming error. For rejects it
// loudly rather than let a warm cache serve one league's lookups under another
// league's scope.
func (c *TradeCache) For(scope league.Scope) *TradeCache {
	if scope.ID() != c.scope.ID() {
		panic(fmt.Sprintf("trade: cache bound to league %q accessed under league %q", c.scope.ID(), scope.ID()))
	}
	return c
}

// Get retrieves a cached result and promotes the key to most-recently-used.
// Returns nil, false on cache miss.
func (c *TradeCache) Get(key string) (*TradeLookupResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}

	c.promote(key)
	return e.Result, true
}

// Set inserts or updates a cache entry. If the key already exists, its result
// is updated and the key is promoted. If the cache is at capacity, the
// least-recently-used entry is evicted first.
func (c *TradeCache) Set(key string, result *TradeLookupResult) {
	// LatestLookups restores listings without MedianTop3 and can carry an outlier
	// flag based on an unconvertible listing.
	derived := *result
	prices := make([]float64, 0, len(derived.Listings))
	for _, listing := range derived.Listings {
		if chaos, ok := listingChaosPrice(listing, derived.DivinePrice); ok {
			prices = append(prices, chaos)
		}
	}
	sort.Float64s(prices)
	derived.MedianTop3 = medianTop3ChaosPrice(prices)
	derived.Signals.PriceOutlier = len(prices) > 0 && priceOutlier(prices[0], medianChaosPrice(prices))
	result = &derived

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.entries[key]; ok {
		c.entries[key].Result = result
		c.entries[key].retryAfter = time.Time{}
		c.promote(key)
		return
	}

	if len(c.entries) >= c.maxSize {
		c.evictOldest()
	}

	c.entries[key] = &cacheEntry{Result: result}
	c.order = append(c.order, key)
}

// RecordFailure delays stale selection without changing the last successful
// lookup or its FetchedAt. Failure metadata is process-local and is discarded
// on success, eviction or restart; it is never a price or an empty-market check.
func (c *TradeCache) RecordFailure(key string, retryAfter time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.entries[key]; ok && retryAfter.After(entry.retryAfter) {
		entry.retryAfter = retryAfter
	}
}

// Delete removes a key from the cache. No-op if the key does not exist.
func (c *TradeCache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.entries[key]; !ok {
		return
	}

	delete(c.entries, key)
	c.removeFromOrder(key)
}

// Warm loads trade lookup results into the cache (e.g. from DB on startup).
func (c *TradeCache) Warm(results []TradeLookupResult) int {
	loaded := 0
	for i := range results {
		key := CacheKey(results[i].Gem, results[i].Variant)
		c.Set(key, &results[i])
		loaded++
	}
	return loaded
}

// Len returns the number of entries in the cache.
func (c *TradeCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// promote moves key to the end of the order slice (most-recently-used).
// Caller must hold c.mu.
func (c *TradeCache) promote(key string) {
	c.removeFromOrder(key)
	c.order = append(c.order, key)
}

// removeFromOrder removes the first occurrence of key from the order slice.
// Caller must hold c.mu.
func (c *TradeCache) removeFromOrder(key string) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

// OldestStale returns the cache key whose FetchedAt is oldest among entries
// matching the filter. Only entries older than minAge and outside a failure
// retry delay are considered.
// Returns ("", false) if nothing qualifies.
func (c *TradeCache) OldestStale(minAge time.Duration, filter func(key string, r *TradeLookupResult) bool) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	cutoff := now.Add(-minAge)
	var oldestKey string
	var oldestTime time.Time

	for key, e := range c.entries {
		if now.Before(e.retryAfter) {
			continue
		}
		if e.Result.FetchedAt.After(cutoff) {
			continue // too fresh
		}
		if filter != nil && !filter(key, e.Result) {
			continue
		}
		if oldestKey == "" || e.Result.FetchedAt.Before(oldestTime) {
			oldestKey = key
			oldestTime = e.Result.FetchedAt
		}
	}
	return oldestKey, oldestKey != ""
}

// GetSnapshot returns a shallow copy of all cached entries keyed by cache key.
// Unlike Get(), this does NOT promote entries (no LRU touch), so it acquires
// the lock only once for the entire batch — ideal for analysis pipelines that
// need to read all entries without 500 individual write-lock acquisitions.
func (c *TradeCache) GetSnapshot() map[string]*TradeLookupResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := make(map[string]*TradeLookupResult, len(c.entries))
	for k, e := range c.entries {
		snap[k] = e.Result
	}
	return snap
}

// evictOldest removes the least-recently-used entry that is not a fixed
// target. Fixed targets are never evicted: ~1,100 gem lookups a day would
// otherwise push them out of a 200-entry cache (POE-329 M2), so the cache may
// exceed capacity by the registry's size when only fixed targets remain.
// Caller must hold c.mu.
func (c *TradeCache) evictOldest() {
	for i, key := range c.order {
		if IsFixedTargetKey(key) {
			continue
		}
		c.order = append(c.order[:i], c.order[i+1:]...)
		delete(c.entries, key)
		return
	}
}
