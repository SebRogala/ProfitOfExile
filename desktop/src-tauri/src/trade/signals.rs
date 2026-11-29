use chrono::Utc;

use super::types::{CheapestStaleness, SellerConcentration, SellerCounts, TradeListingDetail, TradeLookupResult, TradeSignals};
use super::url::trade_search_url;

// Trade price definition: docs/TRADE-LIFECYCLE.md#trade-price-definition.
const TRADE_PRICE_LISTING_COUNT: usize = 3;

/// Normalize a listing price to chaos using the divine exchange rate.
pub fn normalize_to_chaos(price: f64, currency: &str, divine_rate: f64) -> f64 {
    if currency == "divine" && divine_rate > 0.0 {
        (price * divine_rate * 10.0).round() / 10.0
    } else {
        price
    }
}

/// Assemble a TradeLookupResult from raw search + fetch data.
/// Mirrors Go's BuildResult in types.go.
pub fn build_result(
    gem: &str,
    variant: &str,
    league: &str,
    query_id: &str,
    total: i32,
    mut listings: Vec<TradeListingDetail>,
    sellers: SellerCounts,
    divine_rate: f64,
) -> TradeLookupResult {
    for l in &mut listings {
        l.chaos_price = normalize_to_chaos(l.price, &l.currency, divine_rate);
    }

    listings.sort_by(|a, b| a.chaos_price.total_cmp(&b.chaos_price));

    let trade_url = if !query_id.is_empty() && !league.is_empty() {
        format!("{}/{}", trade_search_url(league), query_id)
    } else {
        String::new()
    };

    let (price_floor, price_ceiling, price_spread, median) = if !listings.is_empty() {
        let chaos: Vec<f64> = listings.iter().map(|l| l.chaos_price).collect();
        let floor = floor_chaos_price(&chaos);
        let ceiling = chaos.iter().copied().fold(0.0f64, f64::max);
        (floor, ceiling, ceiling - floor, median_chaos_price(&chaos))
    } else {
        (0.0, 0.0, 0.0, 0.0)
    };

    let cheapest: Vec<f64> = listings.iter()
        .take(TRADE_PRICE_LISTING_COUNT)
        .map(|l| l.chaos_price)
        .collect();
    let median_top3 = median_chaos_price(&cheapest);
    let signals = compute_signals(&listings, sellers);

    TradeLookupResult {
        gem: gem.to_string(),
        variant: variant.to_string(),
        league: league.to_string(),
        total,
        price_floor,
        price_ceiling,
        price_spread,
        median_top10: median,
        median_top3,
        listings,
        signals,
        divine_price: divine_rate,
        trade_url,
        fetched_at: Utc::now(),
    }
}

/// Read the seller spread of a listing sample.
/// Mirrors Go's ClassifySellerConcentration in types.go, which owns the rule.
fn classify_seller_concentration(listing_count: i32, sellers: SellerCounts) -> SellerConcentration {
    let mut top = sellers.top_listings;
    if sellers.unique > 0 {
        top = top.max((listing_count + sellers.unique - 1) / sellers.unique);
    }
    if top >= 2 && 2 * top > listing_count {
        SellerConcentration::Monopoly
    } else if sellers.unique >= 8 {
        SellerConcentration::Normal
    } else if sellers.unique >= 5 {
        SellerConcentration::Concentrated
    } else {
        SellerConcentration::Thin
    }
}

/// Compute market health signals from the top listings and the seller counts
/// among them (seller names are never kept).
/// Mirrors Go's ComputeSignals in types.go.
pub fn compute_signals(listings: &[TradeListingDetail], sellers: SellerCounts) -> TradeSignals {
    if listings.is_empty() {
        return TradeSignals::default();
    }

    let concentration = classify_seller_concentration(listings.len() as i32, sellers);

    let age = Utc::now() - listings[0].indexed_at;
    let staleness = match age.num_hours() {
        h if h < 1 => CheapestStaleness::Fresh,
        h if h < 6 => CheapestStaleness::Aging,
        _ => CheapestStaleness::Stale,
    };

    let chaos: Vec<f64> = listings.iter().map(|l| l.chaos_price).collect();
    let median = median_chaos_price(&chaos);
    let outlier = listings[0].chaos_price < median * 0.5;

    TradeSignals {
        seller_concentration: concentration,
        cheapest_staleness: staleness,
        price_outlier: outlier,
        unique_accounts: sellers.unique,
        top_seller_listings: sellers.top_listings,
    }
}

/// Median of a set of chaos prices. Takes bare prices rather than listings so
/// the mercenary result path can reuse it without a gem-shaped listing type
/// (POE-202).
pub(crate) fn median_chaos_price(prices: &[f64]) -> f64 {
    if prices.is_empty() {
        return 0.0;
    }
    let mut prices: Vec<f64> = prices.to_vec();
    prices.sort_by(|a, b| a.total_cmp(b));
    let n = prices.len();
    if n % 2 == 0 {
        ((prices[n / 2 - 1] + prices[n / 2]) / 2.0 * 100.0).round() / 100.0
    } else {
        prices[n / 2]
    }
}

/// Cheapest of a set of chaos prices, or 0.0 when there are none.
///
/// Ordered with `total_cmp`, the same total order the listing sort in
/// `build_result` uses, so the floor is the first row of the rendered table
/// whether the caller pre-sorted or not.
pub(crate) fn floor_chaos_price(prices: &[f64]) -> f64 {
    prices
        .iter()
        .copied()
        .min_by(|a, b| a.total_cmp(b))
        .unwrap_or(0.0)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde::Deserialize;

    #[test]
    fn populated_lookup_serializes_captured_league() {
        let built = result(&vectors().remove(0));
        let json = serde_json::to_value(built).unwrap();
        assert_eq!(json["league"], "Test League");
    }

    #[test]
    fn zero_result_lookup_serializes_captured_league_without_url() {
        let built = build_result("Gem", "20/20", "League A", "", 0, vec![], SellerCounts::default(), 0.0);
        let json = serde_json::to_value(built).unwrap();
        assert_eq!(json["tradeUrl"], "");
        assert_eq!(json["league"], "League A");
    }

    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct PriceVector {
        name: String,
        divine_rate: f64,
        listings: Vec<RawPrice>,
        median_top3: f64,
        median_top10: f64,
    }

    #[derive(Deserialize)]
    struct RawPrice {
        price: f64,
        currency: String,
    }

    fn vectors() -> Vec<PriceVector> {
        // Shared with TestBuildResult_TradePriceVectors in internal/trade/types_test.go.
        serde_json::from_str(include_str!(
            "../../../../internal/trade/testdata/trade-price-vectors.json"
        )).unwrap()
    }

    fn result(vector: &PriceVector) -> TradeLookupResult {
        let listings = vector.listings.iter().map(|raw| TradeListingDetail {
            price: raw.price,
            currency: raw.currency.clone(),
            chaos_price: 0.0,
            indexed_at: Utc::now(),
            gem_level: 20,
            gem_quality: 20,
            corrupted: false,
        }).collect();
        build_result("Gem", "20/20", "Test League", "query", 10, listings, SellerCounts { unique: 1, top_listings: 1 }, vector.divine_rate)
    }

    mod keep_happy {
        use super::super::*;
        use serde::Deserialize;

        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct UrlVector {
            league: String,
            query_id: String,
            trade_url: String,
        }

        #[test]
        fn trade_url_escapes_league_like_go() {
            // Shared with the Go trade-search URL test in internal/trade.
            let vectors: Vec<UrlVector> = serde_json::from_str(include_str!(
                "../../../../internal/trade/testdata/trade-url-vectors.json"
            )).unwrap();
            assert!(!vectors.is_empty());
            for v in &vectors {
                let result = build_result("Gem", "20/20", &v.league, &v.query_id, 0, vec![], SellerCounts::default(), 0.0);
                assert_eq!(result.trade_url, v.trade_url);
            }
        }

        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct SignalVector {
            name: String,
            unique_accounts: i32,
            #[serde(default)]
            top_seller_listings: i32,
            cheapest_age_minutes: i64,
            chaos_prices: Vec<f64>,
            seller_concentration: String,
            cheapest_staleness: String,
            price_outlier: bool,
        }

        #[test]
        fn signal_thresholds_match_go() {
            // Shared with TestKeepHappy_ComputeSignalsMatchesSharedSignalVectors in internal/trade/types_test.go.
            let vectors: Vec<SignalVector> = serde_json::from_str(include_str!(
                "../../../../internal/trade/testdata/trade-signal-vectors.json"
            )).unwrap();
            assert!(!vectors.is_empty());
            for v in &vectors {
                let now = Utc::now();
                let mut listings: Vec<TradeListingDetail> = v.chaos_prices.iter().map(|&p| TradeListingDetail {
                    price: p,
                    currency: "chaos".to_string(),
                    chaos_price: p,
                    indexed_at: now,
                    gem_level: 20,
                    gem_quality: 20,
                    corrupted: false,
                }).collect();
                let (want_unique, want_top) = if let Some(first) = listings.first_mut() {
                    first.indexed_at = now - chrono::Duration::minutes(v.cheapest_age_minutes);
                    (v.unique_accounts, v.top_seller_listings)
                } else {
                    (0, 0)
                };
                let sellers = SellerCounts { unique: v.unique_accounts, top_listings: v.top_seller_listings };
                let got = serde_json::to_value(compute_signals(&listings, sellers)).unwrap();
                assert_eq!(got["sellerConcentration"], v.seller_concentration.as_str(), "{}", v.name);
                assert_eq!(got["cheapestStaleness"], v.cheapest_staleness.as_str(), "{}", v.name);
                assert_eq!(got["priceOutlier"], v.price_outlier, "{}", v.name);
                assert_eq!(got["uniqueAccounts"], want_unique, "{}", v.name);
                assert_eq!(got["topSellerListings"], want_top, "{}", v.name);
            }
        }
    }

    #[test]
    fn built_trade_price_matches_shared_vectors() {
        for vector in vectors() {
            assert_eq!(result(&vector).median_top3, vector.median_top3, "{}", vector.name);
        }
    }

    #[test]
    fn existing_median_still_uses_all_fetched_listings() {
        for vector in vectors() {
            assert_eq!(result(&vector).median_top10, vector.median_top10, "{}", vector.name);
        }
    }

    #[test]
    fn built_trade_price_serializes_for_the_widget() {
        for vector in vectors() {
            let json = serde_json::to_value(result(&vector)).unwrap();
            assert_eq!(json["medianTop3"], vector.median_top3, "{}", vector.name);
        }
    }
}
