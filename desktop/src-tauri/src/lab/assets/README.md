# Divine Font probe assets

Current production inputs, derived 2026-11-16 from the committed real capture
`desktop/src-tauri/tests/fixtures/lab/font-gems-1080p.png` (1920×1080,
ui_scale 0.90). Both KBM PNGs are lossless crops at source scale, with no repainting:

| Asset | Source rectangle [x,y,w,h] |
| --- | --- |
| divine-font-title.png | [540,216,176,40] |
| divine-font-confirm-lit.png | [542,466,170,36] |

`ffmpeg -i <source> -vf crop=<w>:<h>:<x>:<y> -frames:v 1 <asset>`
produced the crops. The title's offset from the middle gem slot and the
CONFIRM offset from the title are measured on this frame. The probe scales
them from the projected outer-slot centre pitch (198 source pixels) and
searches a small rounding margin. Templates use Lanczos3 resizing before the
appearance comparison; rounded icon width is not used as a scale estimate.

## Controller CONFIRM

The controller UI draws CONFIRM as an orange plate with a separate RB badge.
`divine-font-confirm-controller.png` is a lossless crop at source scale, with
no repainting, of the plate without the badge, from the committed real capture
`desktop/src-tauri/tests/fixtures/lab/font-gems-controller-3440x1440-crop.png`
(sha256 `4d61dde007efb5015bdddf026ea72e54d90e4b0b04e3d2d9a1660d49f7ee3ecf`):

| Asset | Source rectangle [x,y,w,h] |
| --- | --- |
| divine-font-confirm-controller.png | [119,359,230,49] |

`ffmpeg -i desktop/src-tauri/tests/fixtures/lab/font-gems-controller-3440x1440-crop.png -vf crop=230:49:119:359 -frames:v 1 desktop/src-tauri/src/lab/assets/divine-font-confirm-controller.png`

Its source frame's outer-slot centre pitch is 268 px, so the probe resizes it
by measured pitch / 268 (the KBM templates by measured pitch / 198) and accepts
it at the KBM CONFIRM's slot-relative position and margin. Its evidence is
limited to this one real frame.

## Evidence limits

The KBM templates' evidence is limited to the one 1080p frame above. Masked/darkened negatives and
resized 4K/16:10 frames in tests are derived evidence, not independent captures.
The error tolerance is an appearance comparison against these pixels, not a
probability or a measured confidence across machines.
