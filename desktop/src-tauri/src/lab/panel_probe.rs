//! Pixel-first gem-choice recognition with an OCR CONFIRM fallback, measured on the real lab fixture.
use std::sync::OnceLock;
use image::{DynamicImage, GenericImageView, RgbImage};
use crate::{capture::Capture, ssot::LabPlacements};

#[derive(Debug, Clone, Copy)]
pub(crate) struct GemPanelEvidence;

fn assets() -> &'static (RgbImage, RgbImage) {
    static ASSETS: OnceLock<(RgbImage, RgbImage)> = OnceLock::new();
    ASSETS.get_or_init(|| (
        image::load_from_memory(include_bytes!("assets/divine-font-title.png")).expect("embedded title").to_rgb8(),
        image::load_from_memory(include_bytes!("assets/divine-font-confirm-lit.png")).expect("embedded confirm").to_rgb8(),
    ))
}

/// Outer-slot centre pitch of the source frame each template was cut from;
/// a template is resized by measured pitch / its own pitch.
const KBM_PITCH: f32 = 198.0;
const CONTROLLER_PITCH: f32 = 268.0;

fn controller_confirm() -> &'static RgbImage {
    static ASSET: OnceLock<RgbImage> = OnceLock::new();
    ASSET.get_or_init(|| image::load_from_memory(include_bytes!("assets/divine-font-confirm-controller.png"))
        .expect("embedded controller confirm").to_rgb8())
}

fn matches(image: &RgbImage, template: &RgbImage, x: i32, y: i32) -> bool {
    let w = template.width() as i32;
    let h = template.height() as i32;
    if x < 0 || y < 0 || w < 8 || h < 4 || x + w > image.width() as i32 || y + h > image.height() as i32 { return false; }
    let n = template.width().div_ceil(2) as u64 * template.height().div_ceil(2) as u64 * 3;
    // Source pixels match exactly. This tolerance admits resize interpolation;
    // masked and darkened patches are rejected by the real-fixture tests.
    let limit = n * 12;
    let mut error = 0u64;
    for ty in (0..template.height()).step_by(2) {
        for tx in (0..template.width()).step_by(2) {
            let actual = image.get_pixel((x + tx as i32) as u32, (y + ty as i32) as u32);
            let expected = template.get_pixel(tx, ty);
            for c in 0..3 { error += actual[c].abs_diff(expected[c]) as u64; }
        }
        if error >= limit { return false; }
    }
    error < limit
}

/// False-positive guard: the Divine Font title must sit in its column anywhere
/// from the frame top down to `max_y`, so a lone CONFIRM does not match.
fn font_title_above_popup(image: &RgbImage, title: &RgbImage, x: i32, max_y: i32, margin: i32) -> bool {
    (0..=max_y).rev().any(|y| (-margin..=margin).any(|dx| matches(image, title, x + dx, y)))
}

#[derive(Clone, Copy, PartialEq)]
enum Templates { Full, HoveredLeft }

pub(crate) fn probe(frame: &Capture, lab: &LabPlacements) -> Option<GemPanelEvidence> {
    probe_with_ocr(frame, lab, Templates::Full, crate::ocr::recognize_text)
}

/// A hovered gem's tooltip covers the right of the title and the KBM CONFIRM.
/// Over slot 2 their left parts, measured on a hovered 1080p KBM frame, still
/// match. Over slot 1, measured on a hovered 1080p KBM frame, too little of them
/// shows, so the popup's left border decides. Slot 3 was checked on composed
/// pixels and a live log only, with no hovered frame.
/// The caller gates this on an armed gem context and a cursor over a slot frame.
pub(crate) fn probe_hovered(frame: &Capture, lab: &LabPlacements) -> Option<GemPanelEvidence> {
    probe_with_ocr(frame, lab, Templates::HoveredLeft, crate::ocr::recognize_text).or_else(|| popup_border(frame, lab))
}

/// The outer-slot centre pitch and its scale against [`KBM_PITCH`].
fn slot_pitch_scale(lab: &LabPlacements) -> Option<(f32, f32)> {
    let centre = |r: [i32;4]| r[0] + r[2] / 2;
    let pitch = (centre(lab.gem_slots[2]) - centre(lab.gem_slots[0])) as f32;
    let scale = pitch / KBM_PITCH;
    (scale.is_finite() && (0.4..=4.0).contains(&scale)).then_some((pitch, scale))
}

/// Lowest [`popup_border_score`] that counts as the gem popup, in RGB levels.
/// Measured at native placements for POE-537: real KBM popups scored 24.25 to
/// 50.14 (hovered slot 1: 50.14), the highest real negative 3.67 (temple).
const POPUP_BORDER_MIN: f32 = 16.0;

/// The gold left end of the gem popup's frame. At 1080p the sampled columns end
/// left of slot 1's hover area, so a tooltip or cursor drawn rightwards from any
/// slot leaves them visible. At some other placements the last column overlaps
/// that area by 1-2 px.
fn popup_border(frame: &Capture, lab: &LabPlacements) -> Option<GemPanelEvidence> {
    let (_, scale) = slot_pitch_scale(lab)?;
    let slot = lab.gem_slots[1];
    let origin = (slot[0] + slot[2] / 2 - (175.0 * scale).round() as i32, slot[1]);
    (-4..=4).any(|dy| (-4..=4).any(|dx| popup_border_score(&frame.image, origin, scale, dx, dy)
        .is_some_and(|score| score >= POPUP_BORDER_MIN))).then_some(GemPanelEvidence)
}

/// The weakest of the top, bottom and left border segments, all moved by the
/// one translation `dx`, `dy` (reference px, as every offset here). `None`
/// when any sample falls outside the frame.
fn popup_border_score(image: &image::DynamicImage, origin: (i32, i32), scale: f32, dx: i32, dy: i32) -> Option<f32> {
    let at = |x: i32, y: i32| (
        origin.0 + ((x + dx) as f32 * scale).round() as i32,
        origin.1 + ((y + dy) as f32 * scale).round() as i32,
    );
    let horizontal = |y: i32| -> Option<f32> {
        let mut best = f32::NEG_INFINITY;
        for shift in -1..=1 {
            best = best.max(line_strength(|side| mean_rgb(image,
                [10, 14, 18, 22, 26, 30].map(|x| at(x, y + shift + side))))?);
        }
        Some(best)
    };
    let left = line_strength(|side| mean_rgb(image, [-15, 0, 15, 30, 45, 60, 75].map(|y| at(side, y))))?;
    Some(horizontal(-30)?.min(horizontal(84)?).min(left))
}

/// How far a line stands out as gold: the lesser of its brightness over the
/// brighter parallel line 4 reference px to either side, and its warmth.
fn line_strength(mean_at: impl Fn(i32) -> Option<[f32; 3]>) -> Option<f32> {
    let brightness = |[r, g, b]: [f32; 3]| (r + g + b) / 3.0;
    let line = mean_at(0)?;
    let neighbour = brightness(mean_at(-4)?).max(brightness(mean_at(4)?));
    let [r, g, b] = line;
    Some((brightness(line) - neighbour).min((r + g) / 2.0 - b))
}

fn mean_rgb<const N: usize>(image: &image::DynamicImage, points: [(i32, i32); N]) -> Option<[f32; 3]> {
    let mut sum = [0u32; 3];
    for (x, y) in points {
        let (x, y) = (u32::try_from(x).ok()?, u32::try_from(y).ok()?);
        if !image.in_bounds(x, y) { return None; }
        let pixel = image.get_pixel(x, y);
        for c in 0..3 { sum[c] += pixel[c] as u32; }
    }
    Some(sum.map(|total| total as f32 / N as f32))
}

/// With a gem selected the KBM CONFIRM turns orange and its pixel templates
/// miss; then the CONFIRM crop is read by `recognize` (the title still decides).
fn probe_with_ocr(frame: &Capture, lab: &LabPlacements, templates: Templates,
    recognize: impl Fn(&DynamicImage) -> Result<Vec<String>, String>) -> Option<GemPanelEvidence> {
    let slot = lab.gem_slots[1];
    let (pitch, scale) = slot_pitch_scale(lab)?;
    let x = slot[0] + slot[2] / 2 - (88.0 * scale).round() as i32;
    let y = slot[1] - (157.0 * scale).round() as i32;
    let (title, confirm) = assets();
    let resize = |template: &RgbImage, template_pitch: f32| {
        let scale = pitch / template_pitch;
        image::imageops::resize(template,
            (template.width() as f32 * scale).round() as u32,
            (template.height() as f32 * scale).round() as u32, image::imageops::FilterType::Lanczos3)
    };
    let (title, confirm) = match templates {
        Templates::Full => (resize(title, KBM_PITCH), resize(confirm, KBM_PITCH)),
        Templates::HoveredLeft => (
            resize(&image::imageops::crop_imm(title, 0, 0, 96, 40).to_image(), KBM_PITCH),
            resize(&image::imageops::crop_imm(confirm, 0, 0, 90, 36).to_image(), KBM_PITCH),
        ),
    };
    let controller = (templates == Templates::Full).then(|| resize(controller_confirm(), CONTROLLER_PITCH));
    let confirm_width = confirm.width().max(controller.as_ref().map_or(0, |c| c.width()));
    let confirm_height = confirm.height().max(controller.as_ref().map_or(0, |c| c.height()));
    let margin = (4.0 * scale).ceil() as i32;
    let (cx, cy) = ((2.0 * scale).round() as i32, (250.0 * scale).round() as i32);
    let left = (x - margin).min(x + cx - margin).max(0);
    let right = (x + margin + title.width() as i32)
        .max(x + cx + margin + confirm_width as i32)
        .min(frame.image.width() as i32);
    let bottom = (y + margin + title.height() as i32)
        .max(y + cy + margin + confirm_height as i32)
        .min(frame.image.height() as i32);
    if right <= left || bottom <= 0 { return None; }
    let image = frame.image.crop_imm(left as u32, 0, (right - left) as u32, bottom as u32).to_rgb8();
    let x = x - left;
    // The KBM template is the grey CONFIRM (a selected gem's orange one is read by
    // OCR below), the controller UI an orange plate (its RB badge sits outside the
    // template); either one at the slot-relative position counts.
    let confirm_found = std::iter::once(&confirm).chain(controller.as_ref()).any(|template| (-margin..=margin)
        .any(|dy| (-margin..=margin).any(|dx| matches(&image, template, x + cx + dx, y + cy + dy))));
    // The Font window behind the popup grows with difficulty (Cruel lifts the
    // title 26 px at 1080p) while the popup and CONFIRM stay fixed to the slots,
    // so the title is searched upward to the frame top rather than at a fixed offset.
    if !font_title_above_popup(&image, &title, x, y + margin, margin) { return None; }
    if confirm_found { return Some(GemPanelEvidence); }
    // The player's frame reads "CONFIR M", so whitespace is dropped before comparing.
    let crop_left = (left + x + cx - margin).max(0);
    let crop_top = (y + cy - margin).max(0);
    // Both forms read the full KBM CONFIRM area: the hovered left part cuts the word.
    let (full_width, full_height) = (assets().1.width() as f32 * pitch / KBM_PITCH, assets().1.height() as f32 * pitch / KBM_PITCH);
    let crop_right = (left + x + cx + margin + full_width.round() as i32).min(frame.image.width() as i32);
    let crop_bottom = (y + cy + margin + full_height.round() as i32).min(frame.image.height() as i32);
    if crop_right <= crop_left || crop_bottom <= crop_top { return None; }
    let crop = frame.image.crop_imm(crop_left as u32, crop_top as u32,
        (crop_right - crop_left) as u32, (crop_bottom - crop_top) as u32);
    recognize(&crop).ok()?.iter()
        .any(|text| text.split_whitespace().collect::<String>().to_uppercase() == "CONFIRM")
        .then_some(GemPanelEvidence)
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::DynamicImage;
    fn frame() -> Capture {
        Capture { image: image::load_from_memory(include_bytes!("../../tests/fixtures/lab/font-gems-1080p.png")).unwrap(),
            monitor_id: 1, origin: (0,0), client: [0,0,1920,1080], timing: Default::default() }
    }
    #[test]
    fn real_gem_choice_matches() { assert!(probe(&frame(), &crate::ssot::placements_for(None).lab).is_some()); }
    #[test]
    fn title_mask_rejects() {
        let mut frame = frame();
        image::imageops::replace(&mut frame.image, &DynamicImage::new_rgb8(176,40), 540,216);
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }
    #[test]
    fn confirm_mask_rejects() {
        let mut frame = frame();
        image::imageops::replace(&mut frame.image, &DynamicImage::new_rgb8(170,36), 542,466);
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }
    #[test]
    fn dark_confirm_rejects() {
        let mut frame = frame();
        let dark = frame.image.crop_imm(542,466,170,36).brighten(-80);
        image::imageops::replace(&mut frame.image, &dark, 542,466);
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }
    #[test]
    fn tiny_frame_rejects() {
        let mut frame = frame(); frame.image = DynamicImage::new_rgb8(1,1);
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }

    #[test]
    fn derived_4k_frame_matches_projected_slots() {
        let mut frame = frame();
        frame.image = frame.image.resize_exact(3840, 2160, image::imageops::FilterType::Lanczos3);
        let screen = crate::ssot::screen_from_geometry(3840, 2160, 1, (0,0), [0,0,3840,2160], 0);
        assert!(probe(&frame, &crate::ssot::placements(&screen).lab).is_some());
    }

    #[test]
    fn derived_16_10_panel_matches_projected_slots() {
        let source = frame();
        let old = crate::ssot::placements_for(None).lab.gem_slots[1];
        let screen = crate::ssot::screen_from_geometry(1920, 1200, 1, (0,0), [0,0,1920,1200], 0);
        let lab = crate::ssot::placements(&screen).lab;
        // Resize the entire real frame: lab.font's OCR crop clips four rows of
        // the title template, so that crop cannot stand in for the whole panel.
        let panel = source.image.resize_exact(2133,1200,image::imageops::FilterType::Lanczos3);
        let slot = lab.gem_slots[1];
        let x = slot[0] + slot[2]/2 - ((old[0]+old[2]/2) as f32 * 1200.0/1080.0).round() as i32;
        let y = slot[1] + slot[3]/2 - ((old[1]+old[3]/2) as f32 * 1200.0/1080.0).round() as i32;
        let mut target = source;
        target.image = DynamicImage::new_rgb8(1920, 1200);
        image::imageops::overlay(&mut target.image, &panel, x as i64, y as i64);
        assert!(probe(&target, &lab).is_some());
    }

    #[test]
    fn flat_frame_rejects() {
        let mut frame = frame();
        frame.image = DynamicImage::ImageRgb8(image::RgbImage::from_pixel(1920,1080,image::Rgb([40,40,40])));
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }

    #[test]
    fn clipped_confirm_rejects() {
        let mut frame = frame();
        frame.image = frame.image.crop_imm(0,0,1920,480);
        assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
    }

    #[test]
    fn unrelated_real_mechanic_frames_reject() {
        for bytes in [include_bytes!("../../tests/fixtures/temple/screen-live-1920x1080.png").as_slice(),
            include_bytes!("../../tests/fixtures/merc-recruit-pc-1080p.png").as_slice()] {
            let mut frame = frame();
            frame.image = image::load_from_memory(bytes).unwrap();
            assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_none());
        }
    }

    #[test]
    fn embedded_assets_are_lossless_source_crops() {
        let frame = frame();
        let (title, confirm) = assets();
        assert_eq!(*title, frame.image.crop_imm(540,216,176,40).to_rgb8());
        assert_eq!(*confirm, frame.image.crop_imm(542,466,170,36).to_rgb8());
    }

    mod keep_regression {
        use super::*;

        // keep:regression (POE-503, Operator-reported): in a Cruel lab the Font window
        // behind the gem pick is taller, so its title sits 26 px higher than in Normal
        // while the 3-gem popup and CONFIRM stay within 1 px, and the pick went undetected.
        // Fixture: the Operator's 1920x1080 JPEG capture (2026-11-26, Cruel lab), rect
        // (x 282, y 138, w 690, h 536) decoded by the `image` crate and saved as PNG
        // without re-encode; pasted back at that offset on a black 1080p canvas.
        #[test]
        fn cruel_font_window_gem_pick_matches() {
            let crop = image::load_from_memory(
                include_bytes!("../../tests/fixtures/lab/font-gems-cruel-1080p-crop.png")).unwrap();
            let mut frame = frame();
            frame.image = DynamicImage::new_rgb8(1920, 1080);
            image::imageops::overlay(&mut frame.image, &crop, 282, 138);
            assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_some(),
                "the Cruel-height Font window's gem pick must be recognised");
        }

        // keep:regression (POE-517, Operator-reported): the transfigure version picker
        // open over a Font window whose option rows stay legible around the popup.
        // Fixture: the Operator's 1026x633 PNG crop pasted at (262, 123) on a black
        // 1080p canvas, the origin where its title and CONFIRM land on
        // `font-gems-1080p.png`'s.
        #[test]
        fn picker_over_legible_font_options_matches() {
            let mut frame = frame();
            frame.image = image::load_from_memory(
                include_bytes!("../../tests/fixtures/lab/font-picker-over-options-1080p.png")).unwrap();
            assert!(probe(&frame, &crate::ssot::placements_for(None).lab).is_some(),
                "the gem picker must be recognised with the options list legible behind it");
        }

        // keep:regression (POE-526, Operator-reported): with the controller UI the Font's
        // CONFIRM is an orange plate with an RB glyph, not the grey KBM one, and the gem
        // pick went undetected with correct Manual gem slots. Fixture: the Operator's
        // 3440x1440 controller capture (2026-11-28), rect (x 2050, y 525, w 470, h 430)
        // cropped losslessly; slots are the Manual-equivalent 65 px icon squares on the
        // 134 px slot pitch, in crop coordinates.
        #[test]
        fn controller_ui_gem_pick_matches() {
            let mut frame = frame();
            frame.image = image::load_from_memory(
                include_bytes!("../../tests/fixtures/lab/font-gems-controller-3440x1440-crop.png")).unwrap();
            let mut lab = crate::ssot::placements_for(None).lab;
            lab.gem_slots = [[70, 236, 65, 65], [204, 236, 65, 65], [338, 236, 65, 65]];
            assert!(probe(&frame, &lab).is_some(),
                "the controller-UI gem pick must be recognised");
        }

        // keep:regression (POE-546, Operator-reported): with a gem selected in the KBM
        // gem picker the CONFIRM turns into an orange plate, the pixel CONFIRM templates
        // miss, and the pick went undetected. Fixture: the player's 3840x2160 @ ui_scale
        // 1.8 capture, rect (x 340, y 190, w 760, h 720) of the player's 1387x1675
        // screenshot cropped losslessly with ffmpeg `crop`. The pink line, the
        // "Font panel" label and the blue slot boxes are the app's region preview drawn
        // on the player's screen; by pixel inspection they overlap neither the title nor
        // the CONFIRM area. The screenshot's pink outline (x 49, y 319) is the Auto Font
        // region (596, 439), so the screenshot starts at (547, 120) on screen; the slots
        // are the Auto 4K slots minus that origin minus the crop origin.
        const SELECTED_CROP_ORIGIN: (i32, i32) = (547 + 340, 120 + 190);

        fn selected_crop() -> (Capture, LabPlacements) {
            let mut frame = frame();
            frame.image = image::load_from_memory(
                include_bytes!("../../tests/fixtures/lab/font-gems-selected-4k-crop.png")).unwrap();
            let screen = crate::ssot::screen_from_geometry(3840, 2160, 1, (0,0), [0,0,3840,2160], 0);
            let mut lab = crate::ssot::placements(&screen).lab;
            lab.gem_slots = lab.gem_slots.map(|[x, y, w, h]|
                [x - SELECTED_CROP_ORIGIN.0, y - SELECTED_CROP_ORIGIN.1, w, h]);
            (frame, lab)
        }

        #[test]
        fn selected_gem_orange_confirm_matches_through_ocr() {
            let (frame, lab) = selected_crop();
            for [x, y, w, h] in lab.gem_slots {
                assert!(x >= 0 && y >= 0 && x + w <= frame.image.width() as i32
                    && y + h <= frame.image.height() as i32, "slot {:?} outside the crop", [x, y, w, h]);
            }
            // The agreed OCR crop for both forms: the full scaled grey KBM CONFIRM
            // template at its slot-relative position, widened by the search margin.
            let centre = |r: [i32; 4]| r[0] + r[2] / 2;
            let pitch = (centre(lab.gem_slots[2]) - centre(lab.gem_slots[0])) as f32;
            let scale = pitch / KBM_PITCH;
            let slot = lab.gem_slots[1];
            let (x, y) = (centre(slot) - (88.0 * scale).round() as i32, slot[1] - (157.0 * scale).round() as i32);
            let (cx, cy) = ((2.0 * scale).round() as i32, (250.0 * scale).round() as i32);
            let margin = (4.0 * scale).ceil() as i32;
            let (tw, th) = ((170.0 * pitch / KBM_PITCH).round() as i32, (36.0 * pitch / KBM_PITCH).round() as i32);
            let left = (x + cx - margin).max(0);
            let top = (y + cy - margin).max(0);
            let right = (x + cx + margin + tw).min(frame.image.width() as i32);
            let bottom = (y + cy + margin + th).min(frame.image.height() as i32);
            // The orange CONFIRM word on the fixture PNG spans x 286..=445, y 641..=662
            // (letter pixels with R > 200, G > 150, B < 170 in the button area).
            assert!(left <= 286 && right > 445 && top <= 641 && bottom > 662,
                "the CONFIRM search area [{left}, {top}, {right}, {bottom}) must contain the whole word");
            let expected = frame.image.crop_imm(left as u32, top as u32,
                (right - left) as u32, (bottom - top) as u32).to_rgb8();
            for templates in [Templates::Full, Templates::HoveredLeft] {
                let called = std::cell::Cell::new(false);
                let recognize = |crop: &DynamicImage| {
                    called.set(true);
                    Ok(if crop.to_rgb8() == expected { vec!["CONFIR M".to_string()] } else { vec![] })
                };
                assert!(probe_with_ocr(&frame, &lab, templates, recognize).is_some(),
                    "the selected-gem picker must be recognised by the OCR CONFIRM fallback");
                assert!(called.get(), "the pixel CONFIRM misses, so the OCR fallback must run");
            }
        }
    }

    mod keep_critical {
        use super::*;

        // keep:critical (silent): a CONFIRM read as the gem picker with no Divine Font
        // title above it makes a false gem read, and the price shown is the wrong
        // item's. The OCR fallback must keep the title check.
        #[test]
        fn ocr_confirm_without_font_title_rejects() {
            let mut frame = frame();
            image::imageops::replace(&mut frame.image, &DynamicImage::new_rgb8(176,40), 540,216);
            let lab = crate::ssot::placements_for(None).lab;
            for templates in [Templates::Full, Templates::HoveredLeft] {
                let recognize = |_: &DynamicImage| Ok(vec!["CONFIR M".to_string()]);
                assert!(probe_with_ocr(&frame, &lab, templates, recognize).is_none(),
                    "a CONFIRM without the Font title must not count as the gem picker");
            }
        }
    }
}
