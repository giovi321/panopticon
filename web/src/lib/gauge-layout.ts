// Gauge card geometry: how many dials fit a card and how they are laid out.
import { capPx } from "@/lib/dashboard"

export const GAUGE_MIN_W = 120
export const GAUGE_MIN_H = 144
export const GAUGE_GAP_X = 8
export const GAUGE_GAP_Y = 12
// Two caption lines under a dial.
export const GAUGE_CAPTION = 40
export const DIAL_MAX = 280
// Width of the board in the wide view, and its column gap.
export const BOARD_PX = 1392
const BOARD_GAP = 32
// The board lays cards on its 12 columns from this window width; below it
// they stack and a card's size is only a wide-grid property.
export const WIDE_MIN_PX = 1024

export function isWideWindow(innerWidth: number): boolean {
  return innerWidth >= WIDE_MIN_PX
}

function limits(bodyW: number, bodyH: number) {
  return {
    maxCols: Math.max(1, Math.floor((bodyW + GAUGE_GAP_X) / (GAUGE_MIN_W + GAUGE_GAP_X))),
    maxRows: Math.max(1, Math.floor((bodyH + GAUGE_GAP_Y) / (GAUGE_MIN_H + GAUGE_GAP_Y))),
  }
}

// gaugeGrid lays n dials in a body of bodyW by bodyH px: as many as fit, in
// the column count that gives the largest dial (fewer columns on a tie).
export function gaugeGrid(bodyW: number, bodyH: number, n: number): { cols: number; rows: number; shown: number; dial: number } {
  if (n <= 0) return { cols: 1, rows: 1, shown: 0, dial: 0 }
  const { maxCols, maxRows } = limits(bodyW, bodyH)
  const shown = Math.min(n, maxCols * maxRows)
  let best = { cols: 1, rows: 1, dial: -1 }
  for (let c = 1; c <= Math.min(shown, maxCols); c++) {
    const rows = Math.ceil(shown / c)
    if (rows > maxRows) continue
    const dial = Math.min(
      (bodyW - (c - 1) * GAUGE_GAP_X) / c,
      ((bodyH - (rows - 1) * GAUGE_GAP_Y) / rows - GAUGE_CAPTION) / 0.86,
      DIAL_MAX,
    )
    if (dial > best.dial) best = { cols: c, rows, dial }
  }
  return { cols: best.cols, rows: best.rows, shown, dial: Math.round(Math.max(0, best.dial)) }
}

// gaugeBodyPx is the box in px the dials of a card of w columns and h rows
// live in, on a board boardW px wide.
export function gaugeBodyPx(w: number, h: number, boardW = BOARD_PX): { w: number; h: number } {
  const col = (boardW - 11 * BOARD_GAP) / 12
  const cardW = w * col + (w - 1) * BOARD_GAP
  return { w: cardW - 26, h: capPx(h) - 62 }
}

// gaugeLayout lays n dials in a card of w columns and h rows: the one
// function of the grid size the board, the preview and the editor share.
export function gaugeLayout(w: number, h: number, n: number, boardW = BOARD_PX) {
  const b = gaugeBodyPx(w, h, boardW)
  return gaugeGrid(b.w, b.h, n)
}

// gaugesFit is how many dials a card of w columns and h rows holds.
export function gaugesFit(w: number, h: number, boardW = BOARD_PX): number {
  const b = gaugeBodyPx(w, h, boardW)
  const { maxCols, maxRows } = limits(b.w, b.h)
  return maxCols * maxRows
}
