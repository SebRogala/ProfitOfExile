use std::{collections::HashMap, sync::LazyLock};

use chrono::Duration;
use serde::{de, Deserialize, Deserializer};

pub(super) const POLICY_JSON: &str = include_str!("../../trade-policy.json");

pub(super) static POLICY: LazyLock<TradePolicy> =
    LazyLock::new(|| parse_policy(POLICY_JSON).expect("invalid embedded trade policy"));

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub(super) struct TradePolicy {
    pub(super) normal_min_sellers: i32,
    pub(super) concentrated_min_sellers: i32,
    pub(super) monopoly_min_top_listings: i32,
    pub(super) monopoly_share: Share,
    pub(super) fresh_below_hours: i32,
    pub(super) aging_below_hours: i32,
    pub(super) outlier_median_factor: f64,
    pub(super) level_pinned_from: i32,
    pub(super) quality_pinned_at: i32,
    #[serde(deserialize_with = "deserialize_folds")]
    diacritic_folds: HashMap<char, char>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct Share {
    pub(super) numerator: i32,
    pub(super) denominator: i32,
}

impl TradePolicy {
    pub(super) fn fold_name(&self, name: &str) -> String {
        name.chars()
            .map(|c| self.diacritic_folds.get(&c).copied().unwrap_or(c))
            .collect()
    }
}

fn deserialize_folds<'de, D>(deserializer: D) -> Result<HashMap<char, char>, D::Error>
where
    D: Deserializer<'de>,
{
    let pairs = Vec::<(char, char)>::deserialize(deserializer)?;
    if pairs.is_empty() {
        return Err(de::Error::custom(
            "diacriticFolds must contain at least one pair",
        ));
    }
    let mut folds = HashMap::with_capacity(pairs.len());
    for (source, target) in pairs {
        if folds.insert(source, target).is_some() {
            return Err(de::Error::custom(format!(
                "duplicate diacritic fold for {source:?}"
            )));
        }
    }
    Ok(folds)
}

pub(super) fn parse_policy(data: &str) -> Result<TradePolicy, String> {
    let policy: TradePolicy = serde_json::from_str(data).map_err(|error| error.to_string())?;
    if policy.concentrated_min_sellers <= 0
        || policy.normal_min_sellers <= policy.concentrated_min_sellers
    {
        return Err("seller thresholds must be positive and increasing".into());
    }
    let share = &policy.monopoly_share;
    if policy.monopoly_min_top_listings <= 0
        || share.numerator <= 0
        || share.numerator >= share.denominator
    {
        return Err(
            "monopoly requires a positive listing minimum and a share between zero and one".into(),
        );
    }
    if policy.fresh_below_hours <= 0
        || policy.aging_below_hours <= policy.fresh_below_hours
        || Duration::hours(i64::from(policy.aging_below_hours))
            .num_nanoseconds()
            .is_none()
    {
        return Err("staleness thresholds must be positive, increasing duration hours".into());
    }
    if !policy.outlier_median_factor.is_finite() || policy.outlier_median_factor <= 0.0 {
        return Err("outlier median factor must be finite and positive".into());
    }
    if policy.level_pinned_from <= 0 || policy.quality_pinned_at <= 0 {
        return Err("market pins must be positive".into());
    }
    Ok(policy)
}
