import { describe, expect, it } from "vitest"
import type { MapData, MapLink, MapNode } from "@/lib/map"
import { ancestors } from "@/lib/highlight"
import { CONT_W, buildView, foldedDetail, frameSize, layoutGraph, shownOf, stackOf, viewStrength, worst } from "@/lib/stacks"

function node(id: string, over: Partial<MapNode> = {}): MapNode {
  return {
    id,
    name: id,
    kind: "container",
    origin: "reported",
    source: "docker",
    doc: "",
    tags: [],
    address: "",
    x: null,
    y: null,
    state: "up",
    issues: 0,
    foldedInto: null,
    ...over,
  }
}

let n = 0
function link(from: string, to: string, type: MapLink["type"]): MapLink {
  return { id: ++n, from, to, type, failurePasses: true, note: "", origin: "docker" }
}

const data: MapData = {
  nodes: [
    node("media", { kind: "vm" }),
    node("media.stack.apps", { name: "apps", kind: "stack", detail: "2 of 3 running" }),
    node("media.paperless", { name: "paperless" }),
    node("media.vaultwarden", { name: "vaultwarden", issues: 1, detail: "restarting" }),
    node("media.job", { name: "job", state: "unknown", detail: "exited (0)" }),
    node("media.certbot", { name: "certbot", state: "unknown", detail: "exited (0)" }),
    node("n8n", { kind: "service" }),
  ],
  links: [
    link("media.stack.apps", "media", "runs_on"),
    link("media.paperless", "media.stack.apps", "member_of"),
    link("media.vaultwarden", "media.stack.apps", "member_of"),
    link("media.job", "media.stack.apps", "member_of"),
    link("media.certbot", "media", "runs_on"),
    link("n8n", "media.paperless", "feeds"),
    link("n8n", "media.vaultwarden", "feeds"),
  ],
}

describe("stacks", () => {
  it("finds members over member_of links to a stack", () => {
    expect([...stackOf(data).keys()].sort()).toEqual(["media.job", "media.paperless", "media.vaultwarden"])
  })

  it("folds a stack into one sign and moves its members' links to it", () => {
    const v = buildView(data, new Set())
    const ids = v.nodes.map((x) => x.node.id).sort()
    expect(ids).toEqual(["media", "media.certbot", "media.stack.apps", "n8n"])
    const stack = v.nodes.find((x) => x.node.id === "media.stack.apps")!
    expect(stack.members?.length).toBe(3)
    expect(stack.issues).toBe(1)
    expect(stack.shown).toBe("warning")
    expect(stack.detail).toBe("3 containers, 1 restarting")
    // Two feeds links into the stack become one; no member_of is drawn.
    expect(v.links.filter((l) => l.from === "n8n").map((l) => l.to)).toEqual(["media.stack.apps"])
    expect(v.links.some((l) => l.type === "member_of")).toBe(false)
    expect(v.hidden.get("media.vaultwarden")).toBe("media.stack.apps")
  })

  it("unfolds a stack into a frame with its containers inside", () => {
    const v = buildView(data, new Set(["media.stack.apps"]))
    const frame = v.nodes.find((x) => x.node.id === "media.stack.apps")!
    expect(frame.frame).toBe(true)
    expect(frame).toMatchObject(frameSize(3))
    const kids = v.nodes.filter((x) => x.parent === "media.stack.apps")
    // In order of attention: the restarting one first.
    expect(kids.map((k) => k.node.name)).toEqual(["vaultwarden", "job", "paperless"])
    expect(kids[1].rel!.x - kids[0].rel!.x).toBe(CONT_W + 10)
    // The frame comes before its members, as xyflow needs.
    expect(v.nodes.indexOf(frame)).toBeLessThan(v.nodes.indexOf(kids[0]))
    expect(v.links.filter((l) => l.from === "n8n").map((l) => l.to).sort()).toEqual(["media.paperless", "media.vaultwarden"])
    // The layout sees the frame, not the containers inside it.
    const g = layoutGraph(v)
    expect(g.nodes.map((x) => x.id).sort()).toEqual(["media", "media.certbot", "media.stack.apps", "n8n"])
    expect(g.links.filter((l) => l.from === "n8n").map((l) => l.to)).toEqual(["media.stack.apps"])
  })

  it("takes the worst state, ignoring stopped members", () => {
    const stack = node("s", { kind: "stack" })
    expect(worst(stack, [node("a", { state: "unknown" }), node("b")])).toBe("up")
    expect(worst(stack, [node("a", { state: "off" }), node("b")])).toBe("up")
    expect(shownOf(node("x", { state: "off" }))).toBe("off")
    expect(worst(stack, [node("a", { state: "down" }), node("b", { detail: "unhealthy" })])).toBe("down")
    expect(shownOf(node("x", { detail: "unhealthy" }))).toBe("warning")
    expect(foldedDetail([node("a", { state: "down" })])).toBe("1 container, 1 down")
  })

  it("lights a folded stack when a member is lit", () => {
    const v = buildView(data, new Set()).nodes.find((x) => x.node.id === "media.stack.apps")!
    const s = viewStrength(v, new Map([["media.stack.apps", 0.25], ["media.paperless", 1]]), new Set(["media.paperless"]))
    expect(s).toEqual({ strength: 1, lit: true })
  })

  it("walks member_of up to the host for the chain", () => {
    expect([...ancestors(new Set(["media.paperless"]), data.links)].sort()).toEqual(["media", "media.stack.apps"])
  })
})
