package trade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"profitofexile/internal/useragent"
)

const (
	defaultTradeBaseURL = "https://www.pathofexile.com"
	tradeClientTimeout  = 10 * time.Second
)

// ErrRateLimited is returned when the GGG trade API responds with 429.
var ErrRateLimited = errors.New("trade: rate limited (429)")

// HTTPStatusError preserves the upstream status for restriction handling while
// retaining a bounded response excerpt for diagnosis.
type HTTPStatusError struct {
	StatusCode int
	Operation  string
	Excerpt    string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("trade %s: status %d: %s", e.Operation, e.StatusCode, e.Excerpt)
}

// Unwrap preserves errors.Is(err, ErrRateLimited) for existing callers.
func (e *HTTPStatusError) Unwrap() error {
	if e.StatusCode == http.StatusTooManyRequests {
		return ErrRateLimited
	}
	return nil
}

// GGG counts every HTTP 4xx toward invalid-request restrictions
// (RESEARCH-poe-trade-api.md). A single invalid request does not by itself
// establish a global restriction; isGlobalRestrictionError identifies the
// statuses for which the gate immediately takes a precautionary pause.
func isInvalidRequestError(err error) bool {
	var statusErr *HTTPStatusError
	return errors.Is(err, ErrRateLimited) ||
		(errors.As(err, &statusErr) && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500)
}

// Authentication/access refusals and 429 pause both pools even without usable
// restriction headers. Other 4xx are request-specific until the flood breaker
// trips; this is the server gate policy selected in POE-297.
func isGlobalRestrictionError(err error) bool {
	var statusErr *HTTPStatusError
	return errors.Is(err, ErrRateLimited) ||
		(errors.As(err, &statusErr) && (statusErr.StatusCode == http.StatusUnauthorized || statusErr.StatusCode == http.StatusForbidden))
}

// Client is an HTTP client for the GGG Path of Exile trade API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	userAgent  string
	leagueName string
}

// NewClient creates a trade API client from the given configuration.
func NewClient(cfg TradeConfig) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: tradeClientTimeout},
		baseURL:    defaultTradeBaseURL,
		userAgent:  useragent.Server(),
		leagueName: cfg.LeagueName,
	}
}

// SetBaseURL overrides the base URL for testing (e.g., httptest.Server.URL).
func (c *Client) SetBaseURL(url string) {
	c.baseURL = url
}

// tradeSearchResp is the GGG trade search API response shape.
type tradeSearchResp struct {
	ID     string   `json:"id"`
	Result []string `json:"result"`
	Total  int      `json:"total"`
}

// tradeFetchResp is the GGG trade fetch API response shape.
type tradeFetchResp struct {
	Result []tradeFetchEntry `json:"result"`
}

type tradeFetchEntry struct {
	Listing tradeFetchListing `json:"listing"`
	Item    tradeFetchItem    `json:"item"`
}

type tradeFetchListing struct {
	Indexed time.Time         `json:"indexed"`
	Account tradeFetchAccount `json:"account"`
	Price   tradeFetchPrice   `json:"price"`
}

type tradeFetchAccount struct {
	Name string `json:"name"`
}

type tradeFetchPrice struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type tradeFetchItem struct {
	Corrupted  bool                 `json:"corrupted"`
	Properties []tradeFetchProperty `json:"properties"`
}

type tradeFetchProperty struct {
	Name   string          `json:"name"`
	Values [][]interface{} `json:"values"`
}

// Search performs a trade search for the given gem name and variant.
// Variants are "level/quality" or "level", with an optional "c" for corrupted gems.
//
// Uses the website-internal API at pathofexile.com/api/trade/search (not the
// official developer API). Returns up to 10,000 result IDs sorted by price asc.
// The response headers contain X-Rate-Limit-* fields for rate limit sync.
//
// Two-step process: Search returns IDs, then Fetch retrieves listing details.
// Both must be called to get usable data. The queryID from Search is required
// for Fetch.
func (c *Client) Search(ctx context.Context, gem, variant string) (*SearchResponse, http.Header, error) {
	numericVariant, corrupted := strings.CutSuffix(variant, "c")
	gemLevel, gemQuality := parseVariant(numericVariant)
	var body []byte
	var err error
	if corrupted {
		filters := map[string]interface{}{
			"corrupted": map[string]interface{}{"option": "true"},
			"gem_level": map[string]interface{}{"min": gemLevel, "max": gemLevel},
		}
		if strings.Contains(numericVariant, "/") {
			filters["quality"] = map[string]interface{}{"min": gemQuality, "max": gemQuality}
		}
		body, err = marshalGemSearchQuery(gem, filters)
	} else {
		body, err = buildSearchQuery(gem, gemLevel, gemQuality)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("build search query: %w", err)
	}
	return c.postSearch(ctx, body)
}

// SearchFixedTarget performs a trade search with a registry target's query in
// the client's league. Fetch is unchanged.
func (c *Client) SearchFixedTarget(ctx context.Context, target FixedTarget) (*SearchResponse, http.Header, error) {
	body, err := buildFixedTargetQuery(target)
	if err != nil {
		return nil, nil, fmt.Errorf("build fixed target query: %w", err)
	}
	return c.postSearch(ctx, body)
}

func (c *Client) postSearch(ctx context.Context, body []byte) (*SearchResponse, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tradeAPISearchURL(c.baseURL, c.leagueName), bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("trade search: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("trade search: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		excerpt, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, resp.Header, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Operation:  "search",
			Excerpt:    string(excerpt),
		}
	}

	var parsed tradeSearchResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, resp.Header, fmt.Errorf("trade search: decode response: %w", err)
	}

	return &SearchResponse{
		QueryID: parsed.ID,
		IDs:     parsed.Result,
		Total:   parsed.Total,
	}, resp.Header, nil
}

// Fetch retrieves listing details for the given result IDs from a prior search.
// At most 10 IDs are fetched (the GGG API limit per request).
// Returns parsed listing details, the distinct-seller and busiest-seller counts
// among them (names are counted here and never copied), raw HTTP headers, and any error.
func (c *Client) Fetch(ctx context.Context, queryID string, ids []string) ([]TradeListingDetail, SellerCounts, http.Header, error) {
	if len(ids) > 10 {
		ids = ids[:10]
	}

	url := fmt.Sprintf("%s/api/trade/fetch/%s?query=%s", c.baseURL, strings.Join(ids, ","), queryID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, SellerCounts{}, nil, fmt.Errorf("trade fetch: create request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, SellerCounts{}, nil, fmt.Errorf("trade fetch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		excerpt, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, SellerCounts{}, resp.Header, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Operation:  "fetch",
			Excerpt:    string(excerpt),
		}
	}

	var parsed tradeFetchResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, SellerCounts{}, resp.Header, fmt.Errorf("trade fetch: decode response: %w", err)
	}

	listings := make([]TradeListingDetail, 0, len(parsed.Result))
	sellers := make(map[string]int, len(parsed.Result))
	for _, entry := range parsed.Result {
		// A null entry (decoded to the zero value) or one without a price has no
		// listing to count: it would add an unnamed seller and a 0 price.
		if entry.Listing.Price.Currency == "" {
			continue
		}
		sellers[entry.Listing.Account.Name]++
		detail := TradeListingDetail{
			Price:     entry.Listing.Price.Amount,
			Currency:  entry.Listing.Price.Currency,
			IndexedAt: entry.Listing.Indexed,
			Corrupted: entry.Item.Corrupted,
		}

		// Extract gem level and quality from item properties.
		for _, prop := range entry.Item.Properties {
			val := extractPropertyValue(prop)
			switch prop.Name {
			case "Level":
				detail.GemLevel = val
			case "Quality":
				detail.GemQuality = val
			}
		}

		listings = append(listings, detail)
	}

	counts := SellerCounts{Unique: len(sellers)}
	for _, n := range sellers {
		counts.TopListings = max(counts.TopListings, n)
	}
	return listings, counts, resp.Header, nil
}

// parseVariant splits a variant string like "20/20" into level and quality.
// A level-only variant has no quality component and returns zero for quality.
func parseVariant(variant string) (int, int) {
	parts := strings.SplitN(variant, "/", 2)
	level, _ := strconv.Atoi(parts[0])
	quality := 0
	if len(parts) == 2 {
		quality, _ = strconv.Atoi(parts[1])
	}
	return level, quality
}

// buildSearchQuery constructs the JSON body for a GGG trade search request.
//
// GGG Trade API query field reference (discovered via testing, not documented):
//
//	query.type     — exact gem name match (NOT query.name which is for uniques,
//	                 NOT query.term which is fuzzy and pulls in transfigured variants)
//
//	status.option  — "securable" = instant buyout only (matches trade site "Buyout" toggle).
//	                 NOT "priced" which includes ~price (negotiable) listings.
//	                 Other values: "any" (all including offline), "online" (currently online only)
//
//	sale_type      — "priced" = has any price tag. Includes both ~b/o AND ~price listings.
//	                 "unpriced" = no price tag at all. NOT the same as "instant buyout".
//
//	collapse       — "true" = one listing per seller account (dedup spam/manipulation)
//
//	misc_filters:
//	  gem_level    — {min, max} for exact level match
//	  quality      — {min, max} for quality range. Bare variants filter only at 20.
//	                 Corrupted variants pin any explicitly supplied quality.
//	  corrupted    — "true" or "false", matching the variant suffix
//
//	type_filters:
//	  category     — "gem" restricts to skill/support gems only
//
// stripDiacritics replaces accented characters with ASCII equivalents.
// GGG trade API returns 0 results for "Maelström" but 35 for "Maelstrom".
var diacriticReplacer = strings.NewReplacer(
	"ö", "o", "ä", "a", "ü", "u", "é", "e", "è", "e", "ê", "e",
	"á", "a", "à", "a", "â", "a", "í", "i", "ó", "o", "ú", "u",
	"Ö", "O", "Ä", "A", "Ü", "U", "É", "E",
)

func stripDiacritics(s string) string { return diacriticReplacer.Replace(s) }

func buildSearchQuery(gem string, gemLevel, gemQuality int) ([]byte, error) {
	miscFilters := map[string]interface{}{
		"corrupted": map[string]interface{}{"option": "false"},
	}
	// Level 20 = exact filter (meaningful breakpoint — 20/20 gems are a distinct market).
	// Level 1 = no filter (a buyer looking for a cheap gem doesn't care if it's lvl 1 or 19).
	if gemLevel >= 20 {
		miscFilters["gem_level"] = map[string]interface{}{"min": gemLevel, "max": gemLevel}
	}
	// Quality 20 = exact 20% filter. Quality 0 = no quality filter (the gem
	// competes in the full market for that level, regardless of quality — a
	// buyer searching for level 20 Kinetic Blast doesn't filter by quality).
	if gemQuality == 20 {
		miscFilters["quality"] = map[string]interface{}{"min": 20, "max": 20}
	}
	// quality 0 or unspecified: no filter applied
	return marshalGemSearchQuery(gem, miscFilters)
}

func marshalGemSearchQuery(gem string, miscFilters map[string]interface{}) ([]byte, error) {
	// GGG trade API uses ASCII gem names — poe.ninja stores Unicode diacritics
	// (e.g., "Maelström" vs "Maelstrom"). Confirmed: search with ö returns 0,
	// search with o returns 35 results. Normalize before querying.
	gem = stripDiacritics(gem)

	// Base gems use "type" for exact match (prevents "Kinetic Blast" from also
	// matching "Kinetic Blast of Clustering"). Transfigured gems (containing " of ")
	// must use "term" because "type" returns "Unknown item base type" for them.
	nameField := "type"
	if strings.Contains(gem, " of ") {
		nameField = "term"
	}

	query := map[string]interface{}{
		"query": map[string]interface{}{
			nameField: gem,
			"stats": []map[string]interface{}{
				{"type": "and", "filters": []interface{}{}},
			},
			"filters": map[string]interface{}{
				"type_filters": map[string]interface{}{
					"filters": map[string]interface{}{
						"category": map[string]string{"option": "gem"},
					},
				},
				"misc_filters": map[string]interface{}{
					"filters": miscFilters,
				},
				"trade_filters": map[string]interface{}{
					"filters": map[string]interface{}{
						// "priced" = has a price tag (buyout or negotiable).
						// Actual instant-buyout filtering is via status "securable".
						"sale_type": map[string]string{"option": "priced"},
						"collapse":  map[string]string{"option": "true"},
					},
				},
			},
			// "securable" = instant buyout only. This is the trade site's "Buyout" toggle.
			// Excludes ~price (negotiable) listings — only ~b/o listings returned.
			"status": map[string]string{"option": "securable"},
		},
		"sort": map[string]string{"price": "asc"},
	}

	return json.Marshal(query)
}

// buildFixedTargetQuery wraps a registry target's query with the instant
// buyout status and ascending price sort; it adds no other filter.
func buildFixedTargetQuery(target FixedTarget) ([]byte, error) {
	query := target.query()
	query["status"] = map[string]string{"option": "securable"}
	return json.Marshal(map[string]interface{}{
		"query": query,
		"sort":  map[string]string{"price": "asc"},
	})
}

// extractPropertyValue parses a numeric value from a GGG item property.
// Properties come as [["20", 0]] where the first element of the inner array
// is the display string (which may include "+" prefix or "%" suffix).
func extractPropertyValue(prop tradeFetchProperty) int {
	if len(prop.Values) == 0 || len(prop.Values[0]) == 0 {
		return 0
	}

	raw, ok := prop.Values[0][0].(string)
	if !ok {
		return 0
	}

	// Strip common prefixes/suffixes: "+20%", "20", etc.
	raw = strings.TrimPrefix(raw, "+")
	raw = strings.TrimSuffix(raw, "%")

	var val int
	fmt.Sscanf(raw, "%d", &val)
	return val
}
