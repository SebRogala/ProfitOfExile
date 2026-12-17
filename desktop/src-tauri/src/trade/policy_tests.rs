mod keep_critical {
    use chrono::{Duration, Utc};
    use serde::Deserialize;
    use serde_json::Value;

    use crate::trade::{
        policy::{parse_policy, POLICY_JSON},
        query::build_search_query_with_mode,
        signals::{build_result, classify_seller_concentration},
        types::{SellerConcentration, SellerCounts, TradeListingDetail},
    };

    // A hard-coded threshold silently ignores changes to the shipped policy.
    #[test]
    fn normal_seller_threshold_changes_classification() {
        let shipped = parse_policy(POLICY_JSON).expect("parse shipped trade policy");
        let mut fields: Value = serde_json::from_str(POLICY_JSON).expect("decode shipped policy");
        fields["normalMinSellers"] = Value::from(9);
        let modified =
            parse_policy(&fields.to_string()).expect("parse policy with raised threshold");

        let sellers = SellerCounts {
            unique: 8,
            top_listings: 1,
        };
        assert_eq!(
            classify_seller_concentration(&shipped, 8, sellers),
            SellerConcentration::Normal,
            "shipped threshold for eight distinct sellers"
        );
        assert_eq!(
            classify_seller_concentration(&modified, 8, sellers),
            SellerConcentration::Concentrated,
            "raised threshold for eight distinct sellers"
        );
    }

    #[derive(Deserialize)]
    struct Vectors {
        signals: Vec<SignalCase>,
        queries: Vec<QueryCase>,
    }

    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct SignalCase {
        name: String,
        prices: Vec<f64>,
        #[serde(default)]
        ages_minutes: Vec<i64>,
        unique: i32,
        top_listings: i32,
        concentration: Value,
        staleness: Value,
        outlier: bool,
    }

    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct QueryCase {
        name: String,
        gem: String,
        level: i32,
        quality: i32,
        name_field: String,
        trade_name: String,
        misc_filters: Value,
    }

    fn vectors() -> Vectors {
        serde_json::from_str(include_str!(
            "../../../../internal/trade/testdata/trade-policy-vectors.json"
        ))
        .expect("valid shared trade policy fixture")
    }

    // Signal drift can silently change the displayed market health.
    #[test]
    fn shared_signal_outcomes() {
        let cases = vectors().signals;
        assert!(!cases.is_empty(), "missing shared trade policy signal cases");
        for case in cases {
            let now = Utc::now();
            let mut listings: Vec<_> = case
                .prices
                .iter()
                .map(|&price| TradeListingDetail {
                    price,
                    currency: "chaos".to_owned(),
                    chaos_price: 0.0,
                    indexed_at: now,
                    gem_level: 1,
                    gem_quality: 0,
                    corrupted: false,
                })
                .collect();
            for (i, age) in case.ages_minutes.iter().enumerate() {
                listings[i].indexed_at = now - Duration::minutes(*age);
            }
            let sellers = SellerCounts {
                unique: case.unique,
                top_listings: case.top_listings,
            };
            let result = build_result(
                "Synthetic Gem",
                "1",
                "",
                "",
                listings.len() as i32,
                listings,
                sellers,
                0.0,
            );
            let signals = serde_json::to_value(result.signals).unwrap();
            assert_eq!(
                signals["sellerConcentration"], case.concentration,
                "{}",
                case.name
            );
            assert_eq!(
                signals["cheapestStaleness"], case.staleness,
                "{}",
                case.name
            );
            assert_eq!(signals["priceOutlier"], case.outlier, "{}", case.name);
        }
    }

    // Query drift can silently search a different gem market.
    #[test]
    fn shared_normal_query_outcomes() {
        let cases = vectors().queries;
        assert!(!cases.is_empty(), "missing shared trade policy query cases");
        for case in cases {
            let variant = format!("{}/{}", case.level, case.quality);
            let body = build_search_query_with_mode(&case.gem, &variant, false);
            let query = &body["query"];
            assert_eq!(
                query[case.name_field.as_str()],
                case.trade_name,
                "{}",
                case.name
            );
            assert_eq!(
                query["filters"]["misc_filters"]["filters"],
                case.misc_filters,
                "{}",
                case.name
            );
        }
    }
}
