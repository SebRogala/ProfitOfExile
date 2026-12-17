use chrono::{Duration, Utc};

use super::policy::{TradePolicy, POLICY};
use super::types::{CheapestStaleness, SellerConcentration, SellerCounts, TradeListingDetail, TradeLookupResult, TradeSignals};
use super::url::trade_search_url;

// Trade price definition: docs/TRADE-LIFECYCLE.md#trade-price-definition.
const TRADE_PRICE_LISTING_COUNT: usize = 3;

/// Convert a listing price to chaos using the rule in Go's resolve.ChaosOf.
fn normalize_to_chaos(price: f64, currency: &str, divine_rate: f64) -> Option<f64> {
    match currency {
        "chaos" => Some(price),
        "divine" if divine_rate > 0.0 => Some((price * divine_rate * 10.0).round() / 10.0),
        _ => None,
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
    listings: Vec<TradeListingDetail>,
    sellers: SellerCounts,
    divine_rate: f64,
) -> TradeLookupResult {
    let mut priced_listings: Vec<_> = listings
        .into_iter()
        .map(|mut listing| {
            let chaos = normalize_to_chaos(listing.price, &listing.currency, divine_rate);
            listing.chaos_price = chaos.unwrap_or(0.0);
            (listing, chaos)
        })
        .collect();
    // Display order and staleness retain the native-price fallback.
    priced_listings.sort_by(|(a, a_price), (b, b_price)| {
        a_price.unwrap_or(a.price).total_cmp(&b_price.unwrap_or(b.price))
    });
    let chaos: Vec<_> = priced_listings.iter().filter_map(|(_, price)| *price).collect();
    let listings: Vec<_> = priced_listings.into_iter().map(|(listing, _)| listing).collect();

    let trade_url = if !query_id.is_empty() && !league.is_empty() {
        format!("{}/{}", trade_search_url(league), query_id)
    } else {
        String::new()
    };

    let price_floor = floor_chaos_price(&chaos);
    let price_ceiling = chaos.iter().copied().fold(0.0f64, f64::max);
    let median = median_chaos_price(&chaos);
    let median_top3 = median_chaos_price(&chaos[..chaos.len().min(TRADE_PRICE_LISTING_COUNT)]);
    let signals = compute_signals_with_prices(&listings, sellers, &chaos);

    TradeLookupResult {
        gem: gem.to_string(),
        variant: variant.to_string(),
        league: league.to_string(),
        total,
        price_floor,
        price_ceiling,
        price_spread: price_ceiling - price_floor,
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
/// Uses the thresholds shared with Go's ClassifySellerConcentration.
pub(super) fn classify_seller_concentration(
    policy: &TradePolicy,
    listing_count: i32,
    sellers: SellerCounts,
) -> SellerConcentration {
    let mut top = sellers.top_listings;
    if sellers.unique > 0 {
        top = top.max((listing_count + sellers.unique - 1) / sellers.unique);
    }
    let share = &policy.monopoly_share;
    if top >= policy.monopoly_min_top_listings
        && i64::from(top) * i64::from(share.denominator)
            > i64::from(listing_count) * i64::from(share.numerator)
    {
        SellerConcentration::Monopoly
    } else if sellers.unique >= policy.normal_min_sellers {
        SellerConcentration::Normal
    } else if sellers.unique >= policy.concentrated_min_sellers {
        SellerConcentration::Concentrated
    } else {
        SellerConcentration::Thin
    }
}

/// Compute market health signals from the top listings and the seller counts
/// among them (seller names are never kept).
/// Mirrors Go's ComputeSignals in types.go.
fn compute_signals_with_prices(
    listings: &[TradeListingDetail],
    sellers: SellerCounts,
    chaos: &[f64],
) -> TradeSignals {
    if listings.is_empty() {
        return TradeSignals::default();
    }

    let concentration = classify_seller_concentration(&POLICY, listings.len() as i32, sellers);

    let age = Utc::now() - listings[0].indexed_at;
    let staleness = if age < Duration::hours(i64::from(POLICY.fresh_below_hours)) {
        CheapestStaleness::Fresh
    } else if age < Duration::hours(i64::from(POLICY.aging_below_hours)) {
        CheapestStaleness::Aging
    } else {
        CheapestStaleness::Stale
    };

    let outlier = !chaos.is_empty()
        && floor_chaos_price(chaos) < median_chaos_price(chaos) * POLICY.outlier_median_factor;

    TradeSignals {
        seller_concentration: concentration,
        cheapest_staleness: staleness,
        price_outlier: outlier,
        unique_accounts: sellers.unique,
        top_seller_listings: sellers.top_listings,
    }
}

// The shared signal vectors supply already-converted prices.
#[cfg(test)]
fn compute_signals(listings: &[TradeListingDetail], sellers: SellerCounts) -> TradeSignals {
    let chaos: Vec<_> = listings.iter().map(|listing| listing.chaos_price).collect();
    compute_signals_with_prices(listings, sellers, &chaos)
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
/// Ordered with `total_cmp`, like the eligible rows in `build_result`.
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

    mod keep_regression {
        use super::*;
        use chrono::Duration;

        #[test]
        fn lookup_prices_use_only_convertible_listings() {
            struct Case {
                name: &'static str,
                listings: &'static [(f64, &'static str, i64)],
                divine_rate: f64,
                // Input row index and expected chaos price, in display order.
                rows: &'static [(usize, f64)],
                // Floor, ceiling, spread, median of three, and full median.
                aggregates: [f64; 5],
                staleness: &'static str,
                outlier: bool,
            }

            let cases = [
                Case {
                    name: "divine without a rate",
                    listings: &[
                        (1.0, "divine", 720),
                        (1.0, "divine", 1),
                        (1.2, "divine", 1),
                        (180.0, "chaos", 1),
                        (190.0, "chaos", 1),
                    ],
                    divine_rate: 0.0,
                    rows: &[(0, 0.0), (1, 0.0), (2, 0.0), (3, 180.0), (4, 190.0)],
                    aggregates: [180.0, 190.0, 10.0, 185.0, 185.0],
                    staleness: "STALE",
                    outlier: false,
                },
                Case {
                    name: "exalted with a positive divine rate",
                    listings: &[(2.0, "exalted", 720), (50.0, "chaos", 1)],
                    divine_rate: 200.0,
                    rows: &[(0, 0.0), (1, 50.0)],
                    aggregates: [50.0, 50.0, 0.0, 50.0, 50.0],
                    staleness: "STALE",
                    outlier: false,
                },
                Case {
                    name: "only one convertible price",
                    listings: &[(10.0, "chaos", 1), (5.0, "exalted", 1), (1.0, "divine", 720)],
                    divine_rate: 0.0,
                    rows: &[(2, 0.0), (1, 0.0), (0, 10.0)],
                    aggregates: [10.0, 10.0, 0.0, 10.0, 10.0],
                    staleness: "STALE",
                    outlier: false,
                },
                Case {
                    name: "divine with a rate joins the median",
                    listings: &[
                        (1.0, "divine", 1),
                        (240.0, "chaos", 1),
                        (260.0, "chaos", 1),
                        (400.0, "chaos", 1),
                    ],
                    divine_rate: 200.0,
                    rows: &[(0, 200.0), (1, 240.0), (2, 260.0), (3, 400.0)],
                    aggregates: [200.0, 400.0, 200.0, 240.0, 250.0],
                    staleness: "FRESH",
                    outlier: false,
                },
                Case {
                    name: "all prices unconvertible",
                    listings: &[(20.0, "exalted", 720), (1.0, "divine", 1), (25.0, "exalted", 720)],
                    divine_rate: 0.0,
                    rows: &[(1, 0.0), (0, 0.0), (2, 0.0)],
                    aggregates: [0.0; 5],
                    staleness: "FRESH",
                    outlier: false,
                },
                Case {
                    name: "exalted cannot trigger a price outlier",
                    listings: &[(2.0, "exalted", 1), (50.0, "chaos", 1), (60.0, "chaos", 1)],
                    divine_rate: 0.0,
                    rows: &[(0, 0.0), (1, 50.0), (2, 60.0)],
                    aggregates: [50.0, 60.0, 10.0, 55.0, 55.0],
                    staleness: "FRESH",
                    outlier: false,
                },
                Case {
                    name: "low chaos price remains an outlier",
                    listings: &[(2.0, "chaos", 1), (50.0, "chaos", 1), (60.0, "chaos", 1)],
                    divine_rate: 0.0,
                    rows: &[(0, 2.0), (1, 50.0), (2, 60.0)],
                    aggregates: [2.0, 60.0, 58.0, 50.0, 50.0],
                    staleness: "FRESH",
                    outlier: true,
                },
                Case {
                    name: "zero chaos price is convertible",
                    listings: &[(0.0, "chaos", 1), (50.0, "chaos", 1), (60.0, "chaos", 1)],
                    divine_rate: 0.0,
                    rows: &[(0, 0.0), (1, 50.0), (2, 60.0)],
                    aggregates: [0.0, 60.0, 60.0, 50.0, 50.0],
                    staleness: "FRESH",
                    outlier: true,
                },
            ];

            let now = Utc::now();
            for case in cases {
                let listings = case.listings.iter().map(|&(price, currency, age)| TradeListingDetail {
                    price,
                    currency: currency.to_string(),
                    chaos_price: 0.0,
                    indexed_at: now - Duration::minutes(age),
                    gem_level: 20,
                    gem_quality: 20,
                    corrupted: false,
                }).collect();
                let top_listings = if case.listings.len() == 5 { 2 } else { 1 };
                let sellers = SellerCounts {
                    unique: case.listings.len() as i32 - top_listings + 1,
                    top_listings,
                };
                let result = build_result("Gem", "20/20", "Test League", "query", 42, listings, sellers, case.divine_rate);
                assert_eq!(
                    [
                        result.price_floor, result.price_ceiling, result.price_spread,
                        result.median_top3, result.median_top10,
                    ],
                    case.aggregates,
                    "{}: price aggregates", case.name,
                );
                let signals = serde_json::to_value(result.signals).unwrap();
                assert_eq!(signals["priceOutlier"], case.outlier, "{}", case.name);
                assert_eq!(signals["cheapestStaleness"], case.staleness, "{}", case.name);
                assert_eq!(signals["sellerConcentration"], "THIN", "{}", case.name);
                assert_eq!(signals["uniqueAccounts"], sellers.unique, "{}", case.name);
                assert_eq!(signals["topSellerListings"], sellers.top_listings, "{}", case.name);
                assert_eq!(result.total, 42, "{}", case.name);
                assert_eq!(result.listings.len(), case.rows.len(), "{}", case.name);
                for (row, &(source, chaos_price)) in result.listings.iter().zip(case.rows) {
                    let (price, currency, age) = case.listings[source];
                    assert_eq!(
                        (row.price, row.currency.as_str(), row.indexed_at, row.chaos_price),
                        (price, currency, now - Duration::minutes(age), chaos_price),
                        "{}: input row {source}", case.name,
                    );
                }
            }
        }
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
