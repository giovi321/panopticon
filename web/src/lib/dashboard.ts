// Status dashboard model: the layout on a 12-column grid, the moves that keep
// it tidy, and the CSS checks of decision 50. The server
// (internal/dashboard) validates the same rules and is the authority; this
// file gives the editor the answer before Done.

export const COLUMNS = 12
// Row height and gaps of the wide grid, in px. Rows are exact in edit mode;
// in view mode a card's h rows are its cap (capPx).
export const ROW_PX = 56
export const GAP_X_PX = 32
export const GAP_Y_PX = 16
export const MAX_ROWS = 400
export const MAX_CARD_CSS = 4 << 10
export const MAX_BOARD_CSS = 16 << 10

export type CardSettings = Record<string, unknown>

export type Card = {
  id: string
  type: string
  x: number
  y: number
  w: number
  h: number
  settings: CardSettings
  css: string
}

export type Layout = { version: 1; cards: Card[]; css: string }

export type Dashboard = {
  id: string
  name: string
  layout: Layout
  isDefault: boolean
  updatedAt?: string
  advanced: boolean
}

export type Size = { w: number; h: number }
export type SizeLimits = { min: Size; maxH: number }

export function collides(a: Pick<Card, "x" | "y" | "w" | "h">, b: Pick<Card, "x" | "y" | "w" | "h">): boolean {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
}

// byReading sorts cards top to bottom, then left to right.
export function byReading(a: Card, b: Card): number {
  return a.y - b.y || a.x - b.x
}

// settle drops every card as high as it goes without overlapping, taking
// them in reading order; on a tie, the card being moved goes first so it
// takes the place it was dropped on. The result is in reading order, which
// is also the phone order (decision 41.4).
export function settle(cards: Card[], movedId?: string): Card[] {
  const order = [...cards].sort((a, b) => byReading(a, b) || (a.id === movedId ? -1 : b.id === movedId ? 1 : 0))
  const placed: Card[] = []
  for (const c of order) {
    let y = 0
    for (;;) {
      const at = { ...c, y }
      const hit = placed.filter((p) => collides(p, at))
      if (hit.length === 0) break
      y = Math.max(...hit.map((p) => p.y + p.h))
    }
    placed.push({ ...c, y })
  }
  return placed.sort(byReading)
}

const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v))

// moveTo puts a card at a grid position (clamped to the grid) and settles.
export function moveTo(cards: Card[], id: string, x: number, y: number): Card[] {
  const next = cards.map((c) => (c.id === id ? { ...c, x: clamp(Math.round(x), 0, COLUMNS - c.w), y: clamp(Math.round(y), 0, MAX_ROWS - c.h) } : c))
  return settle(next, id)
}

// resizeTo changes a card's size within its limits and settles.
export function resizeTo(cards: Card[], id: string, w: number, h: number, lim: SizeLimits): Card[] {
  const next = cards.map((c) => {
    if (c.id !== id) return c
    const nw = clamp(Math.round(w), lim.min.w, COLUMNS - c.x)
    return { ...c, w: nw, h: clamp(Math.round(h), lim.min.h, lim.maxH) }
  })
  return settle(next, id)
}

const overlapsColumns = (a: Card, b: Card) => a.x < b.x + b.w && b.x < a.x + a.w

// step moves a card one place with the keyboard. Up and down jump past the
// nearest card above or below in the same columns, so a card can pass
// another even though every card sits as high as it can.
export function step(cards: Card[], id: string, dir: "up" | "down" | "left" | "right"): Card[] {
  const c = cards.find((k) => k.id === id)
  if (!c) return cards
  if (dir === "left") return moveTo(cards, id, c.x - 1, c.y)
  if (dir === "right") return moveTo(cards, id, c.x + 1, c.y)
  const others = cards.filter((k) => k.id !== id && overlapsColumns(k, c))
  if (dir === "up") {
    const above = others.filter((k) => k.y < c.y).sort((a, b) => b.y - a.y)[0]
    return above ? moveTo(cards, id, c.x, above.y) : cards
  }
  const below = others.filter((k) => k.y > c.y || (k.y === c.y && k.x > c.x)).sort((a, b) => a.y - b.y)[0]
  return below ? moveTo(cards, id, c.x, below.y + 1) : cards
}

// firstFree is the first place, top to bottom then left to right, where a
// card of this size fits.
export function firstFree(cards: Card[], size: Size): { x: number; y: number } {
  for (let y = 0; y < MAX_ROWS; y++) {
    for (let x = 0; x + size.w <= COLUMNS; x++) {
      if (!cards.some((c) => collides(c, { x, y, w: size.w, h: size.h }))) return { x, y }
    }
  }
  return { x: 0, y: Math.max(0, ...cards.map((c) => c.y + c.h)) }
}

// repack places the cards again in list order, each at the first free
// place. A move on the phone list uses it, so the wide grid follows the
// order the owner set there.
export function repack(cards: Card[]): Card[] {
  const placed: Card[] = []
  for (const c of cards) placed.push({ ...c, ...firstFree(placed, c) })
  return placed
}

// swap moves a card one place up or down the phone list and repacks.
export function swap(cards: Card[], id: string, dir: -1 | 1): Card[] {
  const i = cards.findIndex((c) => c.id === id)
  const j = i + dir
  if (i < 0 || j < 0 || j >= cards.length) return cards
  const next = [...cards]
  ;[next[i], next[j]] = [next[j], next[i]]
  return repack(next)
}

// newCardId is a free id for a card of this type.
export function newCardId(cards: Card[], type: string): string {
  const base = type.toLowerCase().replace(/[^a-z0-9-]/g, "-").slice(0, 30) || "card"
  if (!cards.some((c) => c.id === base)) return base
  for (let n = 2; ; n++) {
    const id = `${base}-${n}`
    if (!cards.some((c) => c.id === id)) return id
  }
}

export const COPY_SUFFIX = " (copy)"
const MAX_TITLE = 60

// copyTitle is the title of a duplicate, cut so the suffix still fits.
export function copyTitle(title: string): string {
  return title.slice(0, MAX_TITLE - COPY_SUFFIX.length) + COPY_SUFFIX
}

// duplicateCard puts a copy of a card directly below it, at the same size,
// and settles so the cards below make room. An unknown id changes nothing.
export function duplicateCard(cards: Card[], id: string, title: string): { cards: Card[]; id: string } {
  const src = cards.find((c) => c.id === id)
  if (!src) return { cards, id: "" }
  const copyId = newCardId(cards, src.type)
  const copy: Card = {
    ...src,
    id: copyId,
    y: src.y + src.h,
    settings: { ...structuredClone(src.settings), title: copyTitle(title) },
  }
  // Cards that start at or below the original's bottom and share the copy's
  // columns move down first, so settle cannot slip one between the two.
  const bottom = src.y + src.h
  const made = cards.map((c) => (c.y >= bottom && c.x < src.x + src.w && src.x < c.x + c.w ? { ...c, y: c.y + src.h } : c))
  return { cards: settle([...made, copy], copyId), id: copyId }
}

// rowsUsed is the number of rows the layout fills.
export function rowsUsed(cards: Card[]): number {
  return Math.max(0, ...cards.map((c) => c.y + c.h))
}

// capPx is the height in px of h rows with the gaps between them.
export function capPx(h: number): number {
  return h * ROW_PX + (h - 1) * GAP_Y_PX
}

// placeView stacks the cards of the wide view mode. View-mode rows are not
// shared tracks, so a card's height never changes a neighbour's: each card
// sits under the lowest card above it in the columns it covers, and a short
// list leaves no band below it while a tall one pushes down only its own
// columns. heightOf is the card's height in px.
export function placeView(cards: Card[], heightOf: (c: Card) => number): { tops: Record<string, number>; height: number } {
  const tops: Record<string, number> = {}
  const placed: Card[] = []
  let height = 0
  for (const c of [...cards].sort(byReading)) {
    let top = 0
    for (const p of placed) {
      if (p.y < c.y && overlapsColumns(p, c)) top = Math.max(top, tops[p.id] + heightOf(p) + GAP_Y_PX)
    }
    tops[c.id] = top
    placed.push(c)
    height = Math.max(height, top + heightOf(c))
  }
  return { tops, height }
}

// foldState says whether a card with a long list shows the fold button, and
// whether the list is cut at the cap now.
export function foldState(natural: number, cap: number, expanded: boolean): { button: boolean; folded: boolean } {
  const button = natural > cap
  return { button, folded: button && !expanded }
}

export type FoldNoun = { one: string; many: string }

// foldLabel is the text of the fold button.
export function foldLabel(expanded: boolean, count?: number, noun?: FoldNoun): string {
  if (expanded) return "Show fewer"
  if (count === undefined || !noun) return "Show all"
  return `Show all ${count} ${count === 1 ? noun.one : noun.many}`
}

// sameLayout compares two layouts as saved.
export function sameLayout(a: Layout, b: Layout): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}

// CSS checks, the same as internal/dashboard/css.go. checkCSS returns null
// when the CSS is allowed, or a sentence saying what is refused.
export function checkCSS(css: string, max: number): string | null {
  const bytes = new TextEncoder().encode(css).length
  if (bytes > max) return `${bytes} bytes; at most ${max}`
  if (css === "") return null
  if (css.includes("\\")) return "Backslash escapes are not allowed"
  const lower = css.toLowerCase()
  for (const w of ["</style", "<!--", "-->"]) if (lower.includes(w)) return `"${w}" is not allowed`
  const plain = stripComments(lower)
  if (typeof plain !== "string") return plain.error
  const braces = checkBraces(plain)
  if (braces) return braces
  const at = /@(import|charset|namespace)\b/.exec(plain)
  if (at) return `${at[0]} is not allowed`
  for (const w of ["expression(", "javascript:", "vbscript:", "behavior:", "behaviour:", "-moz-binding"]) {
    if (plain.includes(w)) return `"${w}" is not allowed`
  }
  const fn = /(^|[^a-z0-9-])(-webkit-)?(image-set|src)\(/.exec(plain)
  if (fn) return `${fn[2] ?? ""}${fn[3]}() is not allowed; use url() with a path on this server`
  const calls = [...plain.matchAll(/url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)/g)]
  if (calls.length !== (plain.match(/url\(/g) ?? []).length) return "url( must hold one quoted or plain address and a closing )"
  for (const c of calls) {
    const target = (c[1] ?? "") + (c[2] ?? "") + (c[3] ?? "")
    if (!localURL(target)) return `url(${target}) points outside this server; only paths on this server and data:image/ are allowed`
  }
  return null
}

function localURL(u: string): boolean {
  const t = u.trim()
  if (t === "") return false
  if (t.startsWith("data:image/")) return true
  if (t.startsWith("//")) return false
  return !/^[a-z][a-z0-9+.-]*:/.test(t)
}

function stripComments(s: string): string | { error: string } {
  let out = ""
  let quote = ""
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (quote) {
      out += c
      if (c === quote) quote = ""
      else if (c === "\n") return { error: "A string runs past the end of its line" }
      continue
    }
    if (c === "/" && s[i + 1] === "*") {
      const end = s.indexOf("*/", i + 2)
      if (end < 0) return { error: "A comment is not closed" }
      out += " "
      i = end + 1
      continue
    }
    if (c === '"' || c === "'") quote = c
    out += c
  }
  if (quote) return { error: "A string is not closed" }
  return out
}

function checkBraces(s: string): string | null {
  const depth: Record<string, number> = { "{": 0, "(": 0, "[": 0 }
  const pair: Record<string, string> = { "}": "{", ")": "(", "]": "[" }
  let quote = ""
  for (const c of s) {
    if (quote) {
      if (c === quote) quote = ""
      continue
    }
    if (c === '"' || c === "'") quote = c
    else if (c in depth) depth[c]++
    else if (c in pair) {
      if (depth[pair[c]] === 0) return `"${c}" closes more than was opened`
      depth[pair[c]]--
    }
  }
  for (const o of ["{", "(", "["]) if (depth[o] !== 0) return `"${o}" is not closed`
  return null
}

// scopeCSS wraps CSS in an @scope block for the element that matches
// selector, so its rules reach only that element and what is inside it.
// :scope in the CSS is the card itself.
export function scopeCSS(css: string, selector: string): string {
  if (!css.trim()) return ""
  return `@scope (${selector}) {\n${css}\n}\n`
}

// cardSelector and boardSelector are the attributes the Status screen puts
// on a card and on the dashboard; the preview in card settings uses its own.
export const cardSelector = (id: string) => `[data-card="${id}"]`
export const previewSelector = (id: string) => `[data-card-preview="${id}"]`
export const boardSelector = (id: string) => `[data-dashboard="${id}"]`

// API

export async function answer<T>(r: Response): Promise<T> {
  if (r.ok) return (await r.json()) as T
  let msg = `${r.url.replace(location.origin, "")} answered ${r.status}`
  try {
    const b = (await r.json()) as { error?: string }
    if (b.error) msg = b.error.replace(/^invalid( dashboard)?:?\s*/i, "")
  } catch {
    // keep the status line
  }
  throw new Error(msg)
}

export const JSON_HEADERS = { "Content-Type": "application/json", Accept: "application/json" }

export function saveDashboard(id: string, layout: Layout): Promise<Dashboard> {
  return fetch(`/api/dashboards/${id}`, { method: "PUT", headers: JSON_HEADERS, body: JSON.stringify({ layout }) }).then(answer<Dashboard>)
}

export function resetDashboard(id: string): Promise<Dashboard> {
  return fetch(`/api/dashboards/${id}/reset`, { method: "POST", headers: { Accept: "application/json" } }).then(answer<Dashboard>)
}

export function rollbackDashboard(id: string, n: number): Promise<Dashboard> {
  return fetch(`/api/dashboards/${id}/versions/${n}/rollback`, { method: "POST", headers: { Accept: "application/json" } }).then(answer<Dashboard>)
}

export type DashboardSettings = { advanced: boolean }

export function saveDashboardSettings(s: DashboardSettings): Promise<DashboardSettings> {
  return fetch("/api/settings/dashboard", { method: "PUT", headers: JSON_HEADERS, body: JSON.stringify(s) }).then(answer<DashboardSettings>)
}
