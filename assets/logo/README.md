# Panopticon logo

The mark is the trail lozenge drawn as an eye: a 30 degree rhombus outline with a small square pupil set on its point, and three rays leaving its upper edges, one straight up from the top vertex and one along the normal of each upper edge. The lozenge ties it to the host state marker and the trail signs of the console; the rays say the tower watches and reports.

## Files

| File | Use |
|---|---|
| `panopticon-mark.svg` | Symbol in sign ink on a transparent 256 square |
| `panopticon-mark-mono.svg` | One-colour symbol in black, for print, stamps and recolouring |
| `panopticon-mark-reversed.svg` | Symbol in sign yellow for the ink plate and dark grounds; strokes thinned by one unit for light-on-dark |
| `panopticon-mark-small.svg` | Small-size cut: heavier strokes and rays, wider gaps. Use below 32 px |
| `panopticon-lockup.svg` | Symbol and wordmark in sign ink. The wordmark is Atkinson Hyperlegible Next at 700, letter-spacing -0.01em, outlined to paths |
| `panopticon-lockup-plate.svg` | The lockup in sign yellow on the ink plate, as in the header |
| `app-icon.svg` | Square app icon: sign ink symbol on a sign-yellow ground, symbol inside the central 62.5 % so maskable crops keep it |
| `favicon.svg` | Small cut on a sign-yellow tile, drawn on a 32 grid |
| `favicon-16.svg` | The favicon redrawn on the 16 px pixel grid (crisp edges) for the 16 px frame; the vector favicon blurs at 16 px |
| `favicon.ico` | 16 px from `favicon-16.svg`, 32 and 48 px from `favicon.svg` |
| `png/` | `favicon-16.png` from `favicon-16.svg`, `favicon-32/48.png` from `favicon.svg`; `app-icon-180/192/512.png` from `app-icon.svg` |

The web app uses copies in `web/public/` (`favicon.svg`, `favicon.ico`, `apple-touch-icon.png`, `icon-192.png`, `icon-512.png`) and an inline copy of the small cut in `web/src/components/panopticon-mark.tsx`. The docs site uses the small cut cropped tight in sign ink as `docs/src/assets/logo.svg` (its header is sign yellow in both themes, so one version serves light and dark) and `favicon.svg` as `docs/public/favicon.svg`.

## Colours

| Name | Token | Hex | Use |
|---|---|---|---|
| Sign yellow | `sign`, oklch(0.86 0.17 90) | `#fcca21` | Ground of the app icon and favicon; the mark and name on the ink plate |
| Sign ink | `sign-ink`, oklch(0.18 0.02 90) | `#151107` | The mark on yellow or light grounds; the ink plate |

The mark is always one colour: sign ink on yellow or light grounds, sign yellow on the ink plate, black or white where only one ink is available. Never blaze red, ochre or alpine blue: those colours carry states in the console.

## Clear space and minimum size

- Clear space around the symbol and the lockup: the length of one ray, about a fifth of the symbol's width, on every side. In the header plate the plate's own padding is the clear space
- Minimum size: the regular symbol at 32 px wide; below that use the small cut, down to 16 px. The lockup at 120 px wide
- Gap between symbol and wordmark in the lockup: half the cap height. The lozenge body is 1.12 times the cap height and its bottom vertex sits on the baseline

## Do not

- Add gradients, shadows, glows or outlines
- Rotate the mark, add rays below the eye, or put it in a triangle
- Recolour the pupil or rays separately from the lozenge
- Set the wordmark in live text in place of the outlined lockup outside the app

## Rebuilding

The files were generated from a geometry script (rhombus at 30 degrees, half-width 96, stroke 20, square pupil with half-diagonal 16, rays 20 wide and 36 long with a 14 gap; the small cut uses stroke 22, pupil 15, rays 26 wide and 36 long with an 18 gap. The 16 px favicon is drawn pixel by pixel in `favicon-16.svg`, where the square pupil resolves to a 2 by 2 block). Edit the SVGs directly for small changes; keep the three cuts in step.
