//! Run-scoped lab identification (POE-285; facts in docs/GAME-FACTS.md).

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum LabKind {
    Normal,
    Cruel,
    Merciless,
    Eternal,
    Offering,
    Dedication,
    Gift,
}

/// The most crafts a Dedication run shows: 2, 3 with Twice Blessed
/// (docs/GAME-FACTS.md § Divine Font). A higher count is Gift's.
const DEDICATION_MAX_CRAFTS: i32 = 3;

#[derive(Default)]
pub struct LabDetection {
    kind: Option<LabKind>,
    layout_difficulty: Option<&'static str>,
    in_lab_area: bool,
    manual_override: bool,
}

impl LabDetection {
    pub fn observe_area(&mut self, level: u32, area: &str) {
        self.in_lab_area = area.contains("Labyrinth");
        if !self.in_lab_area {
            return;
        }
        let kind = match level {
            33 => Some(LabKind::Normal),
            55 => Some(LabKind::Cruel),
            68 => Some(LabKind::Merciless),
            75 => Some(LabKind::Eternal),
            83 => Some(LabKind::Offering),
            _ => None,
        };
        if area != "Labyrinth_Airlock" {
            let difficulty = match kind {
                Some(LabKind::Normal) => Some("Normal"),
                Some(LabKind::Cruel) => Some("Cruel"),
                Some(LabKind::Merciless) => Some("Merciless"),
                Some(LabKind::Eternal | LabKind::Offering) => Some("Uber"),
                _ => None,
            };
            if difficulty.is_some() {
                self.layout_difficulty = difficulty;
            }
        }
        if self.kind.is_none() {
            self.kind = kind;
        }
    }

    pub fn layout_difficulty(&self) -> Option<&'static str> {
        self.layout_difficulty
    }

    pub fn observe_font<'a>(
        &mut self,
        options: impl IntoIterator<Item = &'a str>,
        crafts_remaining: Option<i32>,
    ) {
        if !self.in_lab_area || self.kind != Some(LabKind::Offering) {
            return;
        }
        // Resolved only on positive evidence: a read with neither (a last
        // craft, OCR-clipped corrupted options) leaves the run unresolved.
        if options.into_iter().any(|option| {
            matches!(
                option,
                "corrupted_transfigured_reroll" | "corrupted_gem_reroll"
            )
        }) {
            self.kind = Some(LabKind::Dedication);
        } else if crafts_remaining.is_some_and(|count| count > DEDICATION_MAX_CRAFTS) {
            self.kind = Some(LabKind::Gift);
        }
    }

    pub fn reset(&mut self) {
        *self = Self::default();
    }

    pub fn override_mode(&mut self) {
        self.manual_override = true;
    }

    pub fn detected_type(&self) -> Option<&'static str> {
        match self.kind? {
            LabKind::Normal => Some("Normal"),
            LabKind::Cruel => Some("Cruel"),
            LabKind::Merciless => Some("Merciless"),
            LabKind::Eternal => Some("Eternal"),
            LabKind::Offering => None,
            LabKind::Dedication => Some("Dedication"),
            LabKind::Gift => Some("Gift"),
        }
    }

    pub fn automatic_mode(&self) -> Option<&'static str> {
        if self.manual_override {
            return None;
        }
        self.detected_type().map(|kind| {
            if kind == "Dedication" {
                "Dedication"
            } else {
                "Normal"
            }
        })
    }
}

#[cfg(test)]
mod lab_detection_tests {
    use super::*;

    fn offering() -> LabDetection {
        let mut detection = LabDetection::default();
        detection.observe_area(83, "EndGame_Labyrinth_boss_3");
        detection
    }

    macro_rules! level_case {
        ($name:ident, $level:expr, $kind:expr) => {
            #[test]
            fn $name() {
                let mut detection = LabDetection::default();
                detection.observe_area($level, "Labyrinth_boss_1");
                assert_eq!(detection.detected_type(), Some($kind));
            }
        };
    }
    level_case!(level_33_identifies_normal, 33, "Normal");
    level_case!(level_55_identifies_cruel, 55, "Cruel");
    level_case!(level_68_identifies_merciless, 68, "Merciless");
    level_case!(level_75_identifies_eternal, 75, "Eternal");

    #[test]
    fn level_83_waits_for_font() {
        assert_eq!(offering().detected_type(), None);
    }

    #[test]
    fn non_lab_area_does_not_identify_lab() {
        let mut detection = LabDetection::default();
        detection.observe_area(75, "MapWorldsBeach");
        assert_eq!(detection.detected_type(), None);
    }

    #[test]
    fn unknown_level_does_not_identify_lab() {
        let mut detection = LabDetection::default();
        detection.observe_area(84, "Labyrinth_boss_1");
        assert_eq!(detection.detected_type(), None);
    }

    #[test]
    fn corrupted_skill_option_identifies_dedication() {
        let mut detection = offering();
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.detected_type(), Some("Dedication"));
    }

    #[test]
    fn corrupted_transfigured_option_takes_precedence_over_count() {
        let mut detection = offering();
        detection.observe_font(["corrupted_transfigured_reroll"], Some(8));
        assert_eq!(detection.detected_type(), Some("Dedication"));
    }

    #[test]
    fn a_read_without_corrupted_options_is_gift_only_above_dedications_crafts() {
        let cases = [(None, None), (Some(3), None), (Some(4), Some("Gift")), (Some(8), Some("Gift")), (Some(9), Some("Gift"))];
        for (crafts, expected) in cases {
            let mut detection = offering();
            detection.observe_font(["transform_random", "transform_direct"], crafts);
            assert_eq!(detection.detected_type(), expected, "crafts remaining {crafts:?}");
        }
    }

    mod keep_regression {
        use super::*;

        #[test]
        fn a_corrupted_option_after_an_unresolved_read_identifies_dedication() {
            let mut detection = offering();
            detection.observe_font(["transform_random"], Some(2));
            detection.observe_font(["corrupted_gem_reroll"], Some(1));
            assert_eq!(detection.detected_type(), Some("Dedication"));
        }
    }

    #[test]
    fn later_font_read_keeps_first_type() {
        let mut detection = offering();
        detection.observe_font(["transform_random"], Some(8));
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.detected_type(), Some("Gift"));
    }

    #[test]
    fn room_change_keeps_first_type() {
        let mut detection = offering();
        detection.observe_font(["transform_random"], Some(8));
        detection.observe_area(83, "EndGame_Labyrinth_end");
        detection.observe_font(["transform_random"], Some(2));
        assert_eq!(detection.detected_type(), Some("Gift"));
    }

    #[test]
    fn portal_return_keeps_first_type() {
        let mut detection = offering();
        detection.observe_font(["transform_random"], Some(8));
        detection.observe_area(60, "Hideout");
        detection.observe_area(83, "EndGame_Labyrinth_end");
        detection.observe_font(["transform_random"], Some(2));
        assert_eq!(detection.detected_type(), Some("Gift"));
    }

    #[test]
    fn font_outside_lab_does_not_resolve_offering() {
        let mut detection = offering();
        detection.observe_area(60, "Hideout");
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.detected_type(), None);
    }

    #[test]
    fn font_without_area_does_not_infer_offering() {
        let mut detection = LabDetection::default();
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.detected_type(), None);
    }

    #[test]
    fn font_does_not_reclassify_standard_lab() {
        let mut detection = LabDetection::default();
        detection.observe_area(75, "Labyrinth_boss_3");
        detection.observe_font(["corrupted_gem_reroll"], Some(8));
        assert_eq!(detection.detected_type(), Some("Eternal"));
    }

    #[test]
    fn reset_allows_next_run_to_detect_different_offering() {
        let mut detection = offering();
        detection.observe_font(["transform_random"], Some(8));
        detection.reset();
        detection.observe_area(83, "EndGame_Labyrinth_boss_3");
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.detected_type(), Some("Dedication"));
    }

    #[test]
    fn dedication_selects_corrupted_comparator() {
        let mut detection = offering();
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.automatic_mode(), Some("Dedication"));
    }

    #[test]
    fn gift_selects_normal_comparator() {
        let mut detection = offering();
        detection.observe_font(["transform_random"], Some(8));
        assert_eq!(detection.automatic_mode(), Some("Normal"));
    }

    #[test]
    fn unresolved_offering_preserves_comparator_selection() {
        assert_eq!(offering().automatic_mode(), None);
    }

    #[test]
    fn manual_override_blocks_automatic_mode() {
        let mut detection = offering();
        detection.override_mode();
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        assert_eq!(detection.automatic_mode(), None);
    }

    #[test]
    fn manual_override_preserves_observed_lab_type() {
        let mut detection = offering();
        detection.observe_font(["corrupted_gem_reroll"], Some(2));
        detection.override_mode();
        assert_eq!(detection.detected_type(), Some("Dedication"));
    }

    #[test]
    fn reset_releases_manual_override() {
        let mut detection = offering();
        detection.override_mode();
        detection.reset();
        detection.observe_area(75, "Labyrinth_boss_1");
        assert_eq!(detection.automatic_mode(), Some("Normal"));
    }
}
