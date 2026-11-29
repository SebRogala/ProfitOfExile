use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

/// TradeLookupResult — mirrors Go's trade.TradeLookupResult exactly
/// so the frontend gets identical JSON shape from both server and desktop.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TradeLookupResult {
    pub gem: String,
    pub variant: String,
    pub league: String,
    pub total: i32,
    pub price_floor: f64,
    pub price_ceiling: f64,
    pub price_spread: f64,
    pub median_top10: f64,
    /// Trade price; see docs/TRADE-LIFECYCLE.md#trade-price-definition.
    pub median_top3: f64,
    pub listings: Vec<TradeListingDetail>,
    pub signals: TradeSignals,
    pub divine_price: f64,
    pub trade_url: String,
    pub fetched_at: DateTime<Utc>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TradeListingDetail {
    pub price: f64,
    pub currency: String,
    pub chaos_price: f64,
    pub indexed_at: DateTime<Utc>,
    pub gem_level: i32,
    pub gem_quality: i32,
    pub corrupted: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TradeSignals {
    pub seller_concentration: SellerConcentration,
    pub cheapest_staleness: CheapestStaleness,
    pub price_outlier: bool,
    pub unique_accounts: i32,
    /// Listings of the busiest seller among the fetched sample; the server
    /// classifies seller concentration from it (see Go ClassifySellerConcentration).
    #[serde(default)]
    pub top_seller_listings: i32,
}

/// Seller counts of one fetched listing sample; names are never kept.
/// Mirrors Go's trade.SellerCounts.
#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct SellerCounts {
    pub unique: i32,
    pub top_listings: i32,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "SCREAMING_SNAKE_CASE")]
pub enum SellerConcentration {
    Normal,
    Concentrated,
    Thin,
    Monopoly,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "SCREAMING_SNAKE_CASE")]
pub enum CheapestStaleness {
    Fresh,
    Aging,
    Stale,
}

impl Default for TradeSignals {
    fn default() -> Self {
        Self {
            seller_concentration: SellerConcentration::Normal,
            cheapest_staleness: CheapestStaleness::Fresh,
            price_outlier: false,
            unique_accounts: 0,
            top_seller_listings: 0,
        }
    }
}

/// One mercenary trade listing.
///
/// Deliberately NOT `TradeListingDetail`: that type mirrors Go's exactly (see
/// the invariant on `TradeLookupResult` above) and is gem-shaped down to
/// `gem_level`/`gem_quality`. A mercenary listing is desktop-only and prices a
/// mercenary, so it gets its own type rather than widening a mirrored one
/// (POE-202).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MercTradeListing {
    /// Seller price normalized with the lookup's webview rate snapshot.
    /// Unavailable when a divine listing has no usable rate.
    pub chaos_price: Option<f64>,
    /// Raw seller currency, kept to show what the seller actually asked for.
    pub currency: String,
    /// Raw seller amount in `currency`.
    pub amount: f64,
    pub account: String,
    /// ISO-8601 timestamp as GGG returned it.
    pub indexed_at: String,
}

/// The result of one auto-search for a captured mercenary (POE-202).
///
/// `query_hash` is the capture identity a late result is discarded by: a
/// result whose hash no longer matches the slice's is answering a question
/// the capture has already moved on from.
///
/// `PartialEq` because the merc SSOT slice carries it and `run::publish`
/// emits only on a real change — an equality that stopped being structural
/// would turn every liveness tick into an `ssot-changed` fan-out.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MercTradeResult {
    pub query_hash: String,
    pub league: String,
    pub total: u32,
    pub listings: Vec<MercTradeListing>,
    /// Cheapest and middle chaos price; unavailable if any listing cannot
    /// be converted with the lookup's rate snapshot.
    pub floor_chaos: Option<f64>,
    pub median_chaos: Option<f64>,
    pub fetched_at_ms: u64,
    /// Set when GGG's complexity budget forced the query to drop support cells
    /// the capture READ — the listings answer a LOOSER question than the panel
    /// showed. Dropping the app's own tier loosening does not set it
    /// (`mercenary::search::CaptureQuery`).
    pub truncated: bool,
}

/// SearchResponse holds parsed GGG trade search results.
#[derive(Debug, Clone)]
pub struct SearchResponse {
    pub query_id: String,
    pub ids: Vec<String>,
    pub total: i32,
}
