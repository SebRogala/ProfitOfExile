package trade

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

// Keep critical: an absent or stale desktop copy silently splits the shipped policy.
func TestKeepCritical_TradePolicyDesktopCopyMatchesSource(t *testing.T) {
	const desktopCopy = "../../desktop/src-tauri/trade-policy.json"
	const regenerate = "cp internal/trade/policy.json desktop/src-tauri/trade-policy.json"

	source, err := os.ReadFile("policy.json")
	if err != nil {
		t.Fatal(err)
	}
	copyBytes, err := os.ReadFile(desktopCopy)
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("desktop policy copy %s is missing. Run from the repository root: %s", desktopCopy, regenerate)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, copyBytes) {
		t.Fatalf("desktop policy copy %s differs from policy.json. Run from the repository root: %s", desktopCopy, regenerate)
	}
}

// Keep critical: signal or query drift silently changes the market a user sees.
func TestKeepCritical_TradePolicySharedOutcomes(t *testing.T) {
	data, err := os.ReadFile("testdata/trade-policy-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Signals []struct {
			Name          string
			Prices        []float64
			AgesMinutes   []int
			Unique        int
			TopListings   int
			Concentration string
			Staleness     string
			Outlier       bool
		}
		Queries []struct {
			Name        string
			Gem         string
			Level       int
			Quality     int
			NameField   string
			TradeName   string
			MiscFilters map[string]any
		}
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Signals) == 0 || len(vectors.Queries) == 0 {
		t.Fatal("trade policy fixture must contain signal and query cases")
	}

	for _, v := range vectors.Signals {
		t.Run(v.Name, func(t *testing.T) {
			now := time.Now()
			listings := make([]TradeListingDetail, len(v.Prices))
			for i, price := range v.Prices {
				listings[i] = TradeListingDetail{ChaosPrice: price, IndexedAt: now}
			}
			for i, age := range v.AgesMinutes {
				listings[i].IndexedAt = now.Add(-time.Duration(age) * time.Minute)
			}
			got := ComputeSignals(listings, SellerCounts{Unique: v.Unique, TopListings: v.TopListings})
			if got.SellerConcentration != v.Concentration {
				t.Errorf("seller concentration = %q, want %q", got.SellerConcentration, v.Concentration)
			}
			if got.CheapestStaleness != v.Staleness {
				t.Errorf("cheapest staleness = %q, want %q", got.CheapestStaleness, v.Staleness)
			}
			if got.PriceOutlier != v.Outlier {
				t.Errorf("price outlier = %t, want %t", got.PriceOutlier, v.Outlier)
			}
		})
	}

	for _, v := range vectors.Queries {
		t.Run(v.Name, func(t *testing.T) {
			body, err := buildSearchQuery(v.Gem, v.Level, v.Quality)
			if err != nil {
				t.Fatal(err)
			}
			var parsed struct {
				Query map[string]json.RawMessage
			}
			if err := json.Unmarshal(body, &parsed); err != nil {
				t.Fatal(err)
			}
			var tradeName string
			if err := json.Unmarshal(parsed.Query[v.NameField], &tradeName); err != nil {
				t.Fatalf("query.%s in %s: %v", v.NameField, body, err)
			}
			if tradeName != v.TradeName {
				t.Errorf("query.%s = %q, want %q", v.NameField, tradeName, v.TradeName)
			}
			var filters struct {
				Misc struct {
					Filters map[string]any
				} `json:"misc_filters"`
			}
			if err := json.Unmarshal(parsed.Query["filters"], &filters); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(filters.Misc.Filters, v.MiscFilters) {
				t.Errorf("misc filters = %v, want %v", filters.Misc.Filters, v.MiscFilters)
			}
		})
	}
}
