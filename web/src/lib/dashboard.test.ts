import { describe, expect, it } from "vitest"
import { copyTitle, duplicateCard, capPx, placeView, foldState, foldLabel, checkCSS, collides, firstFree, moveTo, newCardId, repack, resizeTo, scopeCSS, settle, step, swap, type Card, MAX_CARD_CSS } from "./dashboard"

const card = (id: string, x: number, y: number, w: number, h: number): Card => ({ id, type: "stat", x, y, w, h, settings: {}, css: "" })
const pos = (cs: Card[]) => Object.fromEntries(cs.map((c) => [c.id, [c.x, c.y, c.w, c.h]]))
const noOverlap = (cs: Card[]) => cs.every((a, i) => cs.every((b, j) => i === j || !collides(a, b)))

describe("layout", () => {
  const base = [card("fleet", 0, 0, 7, 8), card("issues", 7, 0, 5, 8), card("tile", 0, 8, 3, 2)]

  it("settles cards as high as they go, in reading order", () => {
    const s = settle([card("a", 0, 5, 3, 2), card("b", 0, 9, 3, 2)])
    expect(pos(s)).toEqual({ a: [0, 0, 3, 2], b: [0, 2, 3, 2] })
  })

  it("a dropped card takes the place and pushes the other down", () => {
    const s = moveTo(base, "tile", 0, 0)
    expect(pos(s).tile).toEqual([0, 0, 3, 2])
    expect(pos(s).fleet).toEqual([0, 2, 7, 8])
    expect(noOverlap(s)).toBe(true)
  })

  it("clamps a move to the grid", () => {
    const s = moveTo(base, "tile", 20, -4)
    expect(pos(s).tile[0]).toBe(9)
    expect(noOverlap(s)).toBe(true)
  })

  it("steps down past the next card and back up", () => {
    const down = step(base, "fleet", "down")
    expect(down.findIndex((c) => c.id === "tile")).toBeLessThan(down.findIndex((c) => c.id === "fleet"))
    expect(pos(down).tile).toEqual([0, 0, 3, 2])
    expect(pos(down).fleet).toEqual([0, 2, 7, 8])
    const up = step(down, "fleet", "up")
    expect(pos(up).fleet).toEqual([0, 0, 7, 8])
    expect(noOverlap(up)).toBe(true)
  })

  it("steps left and right inside the grid", () => {
    expect(pos(step(base, "tile", "right")).tile).toEqual([1, 8, 3, 2])
    expect(pos(step(base, "tile", "left")).tile).toEqual([0, 8, 3, 2])
  })

  it("resizes within the limits", () => {
    const lim = { min: { w: 2, h: 2 }, maxH: 6 }
    expect(pos(resizeTo(base, "tile", 1, 20, lim)).tile).toEqual([0, 8, 2, 6])
    const wide = resizeTo(base, "tile", 12, 2, lim)
    expect(pos(wide).tile).toEqual([0, 8, 12, 2])
    expect(noOverlap(resizeTo(base, "fleet", 9, 8, { min: { w: 4, h: 3 }, maxH: 40 }))).toBe(true)
  })

  it("finds the first free place", () => {
    expect(firstFree(base, { w: 3, h: 2 })).toEqual({ x: 3, y: 8 })
    expect(firstFree([], { w: 12, h: 2 })).toEqual({ x: 0, y: 0 })
  })

  it("repacks in list order for the phone moves", () => {
    const r = repack([card("issues", 7, 0, 5, 8), card("fleet", 0, 0, 7, 8)])
    expect(pos(r)).toEqual({ issues: [0, 0, 5, 8], fleet: [5, 0, 7, 8] })
    const s = swap(r, "fleet", -1)
    expect(s.map((c) => c.id)).toEqual(["fleet", "issues"])
    expect(pos(s)).toEqual({ fleet: [0, 0, 7, 8], issues: [7, 0, 5, 8] })
    expect(swap(s, "fleet", -1)).toBe(s)
  })

  it("names new cards without clashes", () => {
    expect(newCardId(base, "stat")).toBe("stat")
    expect(newCardId([...base, card("stat", 3, 8, 3, 2)], "stat")).toBe("stat-2")
  })
})

describe("card css", () => {
  it("allows CSS that stays in the card", () => {
    for (const css of [
      "",
      ":scope { outline: 1px solid red }",
      "h2 { color: var(--blaze) }",
      ":scope { background: url(/favicon.svg) }",
      ":scope { background: url('data:image/svg+xml;utf8,<svg/>') }",
      "/* url(https://x) */ :scope { color: red }",
      '@media (max-width: 40rem) { :scope { display: none } }',
    ]) {
      expect(checkCSS(css, MAX_CARD_CSS), css).toBeNull()
    }
  })

  it("refuses CSS that loads from elsewhere or leaves the scope", () => {
    for (const css of [
      "@import url(/x.css);",
      ":scope { background: url(https://evil.example/x.png) }",
      ":scope { background: url(//evil.example/x.png) }",
      ':scope { background: url("javascript:alert(1)") }',
      ":scope { width: expression(alert(1)) }",
      ":scope { background: image-set('https://x' 1x) }",
      "} body { display: none } :scope {",
      ":scope { color: red",
      "/* open",
      ":scope { background: u\\72l(https://x) }",
      "</style><script>alert(1)</script>",
    ]) {
      expect(checkCSS(css, MAX_CARD_CSS), css).not.toBeNull()
    }
    expect(checkCSS("a".repeat(MAX_CARD_CSS + 1), MAX_CARD_CSS)).toMatch(/at most/)
  })

  it("wraps CSS in an @scope block", () => {
    expect(scopeCSS("h2 { color: red }", '[data-card="fleet"]')).toBe('@scope ([data-card="fleet"]) {\nh2 { color: red }\n}\n')
    expect(scopeCSS("  ", '[data-card="fleet"]')).toBe("")
  })
})

describe("view placement", () => {
  const c = (id: string, x: number, y: number, w: number, h: number): Card => ({ ...card(id, x, y, w, h), type: "t" })
  const sized = (px: Record<string, number>) => (k: Card) => px[k.id] ?? capPx(k.h)
  it("sizes a cap from rows and gaps", () => {
    expect(capPx(1)).toBe(56)
    expect(capPx(5)).toBe(344)
    expect(capPx(8)).toBe(560)
  })
  it("keeps the card under a chart in place when the list beside it is tall", () => {
    const cards = [c("chart", 0, 0, 6, 5), c("disks", 6, 0, 6, 5), c("under-chart", 0, 5, 6, 2), c("under-disks", 6, 5, 6, 2)]
    const p = placeView(cards, sized({ disks: 900 }))
    expect(p.tops).toEqual({ chart: 0, disks: 0, "under-chart": 360, "under-disks": 916 })
    expect(p.height).toBe(916 + 128)
  })
  it("moves cards up under a short list, leaving no band", () => {
    expect(placeView([c("hosts", 0, 0, 7, 8), c("next", 0, 8, 7, 2)], sized({ hosts: 100 })).tops.next).toBe(116)
  })
  it("puts a card that spans both columns under the lower of them", () => {
    const cards = [c("chart", 0, 0, 6, 5), c("disks", 6, 0, 6, 5), c("wide", 0, 5, 12, 2)]
    expect(placeView(cards, sized({ disks: 900 })).tops.wide).toBe(916)
  })
  it("places in reading order whatever the input order", () => {
    const cards = [c("b", 0, 2, 4, 1), c("a", 0, 0, 4, 2)]
    expect(placeView(cards, sized({})).tops).toEqual({ a: 0, b: 144 })
  })
  it("places nothing for an empty layout", () => {
    expect(placeView([], sized({}))).toEqual({ tops: {}, height: 0 })
  })
})

describe("fold", () => {
  it("shows no button when the content fits the cap, exactly or under", () => {
    expect(foldState(300, 344, false)).toEqual({ button: false, folded: false })
    expect(foldState(344, 344, false)).toEqual({ button: false, folded: false })
  })
  it("folds content taller than the cap until expanded", () => {
    expect(foldState(900, 344, false)).toEqual({ button: true, folded: true })
    expect(foldState(900, 344, true)).toEqual({ button: true, folded: false })
  })
  it("labels the button with the full count", () => {
    const disks = { one: "disk", many: "disks" }
    expect(foldLabel(false, 20, disks)).toBe("Show all 20 disks")
    expect(foldLabel(false, 1, disks)).toBe("Show all 1 disk")
    expect(foldLabel(true, 20, disks)).toBe("Show fewer")
    expect(foldLabel(false)).toBe("Show all")
  })
})

describe("duplicateCard", () => {
  const mk = (): Card[] => [
    { ...card("gauge", 0, 0, 6, 3), type: "gauge", settings: { title: "Gauges", gauges: [{ key: "a" }] } },
    card("b", 0, 3, 6, 4),
    card("c", 6, 0, 6, 5),
  ]

  it("puts the copy under the original and moves the cards below down", () => {
    const out = duplicateCard(mk(), "gauge", "Gauges")
    expect(out.id).toBe("gauge-2")
    const p = pos(out.cards)
    expect(p["gauge-2"]).toEqual([0, 3, 6, 3])
    expect(p.b).toEqual([0, 6, 6, 4])
    expect(p.c).toEqual([6, 0, 6, 5])
    expect(out.cards.find((c) => c.id === "gauge-2")!.settings.title).toBe("Gauges (copy)")
    expect(noOverlap(out.cards)).toBe(true)
  })

  it("does not share settings with the original", () => {
    const out = duplicateCard(mk(), "gauge", "Gauges")
    const a = out.cards.find((c) => c.id === "gauge")!
    const b = out.cards.find((c) => c.id === "gauge-2")!
    expect(a.settings).not.toBe(b.settings)
    ;(b.settings.gauges as { key: string }[])[0].key = "z"
    expect((a.settings.gauges as { key: string }[])[0].key).toBe("a")
  })

  it("a card at the bottom of its column gets its copy directly under it", () => {
    const out = duplicateCard(mk(), "c", "C")
    expect(out.cards.find((c) => c.id === out.id)!.y).toBe(5)
    expect(noOverlap(out.cards)).toBe(true)
  })

  it("keeps the copy directly under the original past a card starting further left", () => {
    const cs = [card("left", 0, 0, 4, 3), card("orig", 4, 0, 4, 3), card("d", 0, 3, 6, 2)]
    const out = duplicateCard(cs, "orig", "Orig")
    const o = out.cards.find((c) => c.id === "orig")!
    const copy = out.cards.find((c) => c.id === out.id)!
    const d = out.cards.find((c) => c.id === "d")!
    expect(copy.y).toBe(o.y + o.h)
    expect(d.y).toBe(copy.y + copy.h)
    expect(noOverlap(out.cards)).toBe(true)
  })

  it("cuts a long title to 60 characters", () => {
    const t = copyTitle("x".repeat(60))
    expect(t).toHaveLength(60)
    expect(t.endsWith(" (copy)")).toBe(true)
  })

  it("an unknown id changes nothing", () => {
    const cs = mk()
    const out = duplicateCard(cs, "nope", "")
    expect(out.cards).toBe(cs)
    expect(out.id).toBe("")
  })
})
