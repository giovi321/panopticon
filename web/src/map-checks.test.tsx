import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { NodeChecks } from "@/map-checks"
import { IssuePage } from "@/issues"
import type { CheckRow } from "@/lib/checks"

// Server rendering runs no effects, so the reads are answered here by URL.
const data = vi.hoisted(() => ({ answers: {} as Record<string, unknown> }))
vi.mock("@/lib/data", async (orig) => ({
  ...(await orig<typeof import("@/lib/data")>()),
  useJSON: (url: string | null) => ({ data: (url && data.answers[url]) || null, error: null, signedOut: false, loaded: true }),
}))

const check = (node: string, id: string, over: Partial<CheckRow> = {}): CheckRow => ({
  ref: `${node}/${id}`,
  node,
  nodeName: node,
  id,
  type: "tcp",
  target: `${node}.example.org:22`,
  origin: "config",
  state: "up",
  affectsNode: false,
  beats: Array.from({ length: 40 }, (_, i) => ({ t: `2026-12-24T10:${String(i).padStart(2, "0")}:00Z`, s: "up" as const })),
  uptime: { "24h": { ratio: 0.9995, counted: 40 }, "30d": { ratio: null, counted: 0 }, "1y": { ratio: null, counted: 0 } },
  rule: "none",
  ...over,
})

describe("NodeChecks", () => {
  it("lists one line per check of the node and none for other nodes", () => {
    data.answers = { "/api/checks?node=host1": [check("host1", "web", { state: "down" }), check("host1", "db"), check("host2", "other")] }
    const out = renderToStaticMarkup(<NodeChecks node="host1" />)
    expect(out.match(/<li/g)).toHaveLength(2)
    expect(out).toContain('href="#/checks/host1/web"')
    expect(out).toContain('href="#/checks/host1/db"')
    expect(out).not.toContain("other")
    expect(out).toContain('data-state="down"')
    expect(out).toContain("99.95%")
    expect(out).toContain("Last 30 results")
  })
  it("shows nothing for a node without checks", () => {
    data.answers = { "/api/checks?node=host1": [] }
    expect(renderToStaticMarkup(<NodeChecks node="host1" />)).toBe("")
  })
})

describe("issue page", () => {
  const issue = { id: 1, local: "L1", ref: "L1", title: "web is down", node: "Host One", severity: "warning", status: "open", opened: "2026-12-24T10:00:00Z", triage: "none" }
  const answers = { "/api/issues/L1": issue, "/api/map": { nodes: [{ id: "host1", name: "Host One" }] } }
  it("links to the checks of the issue's node", () => {
    data.answers = { ...answers, "/api/checks?node=host1": [check("host1", "web")] }
    const out = renderToStaticMarkup(<IssuePage issueRef="L1" tick={0} />)
    expect(out).toMatch(/<a[^>]*href="#\/checks\?node=host1"[^>]*>Checks</)
  })
  it("has no link when the node has no checks", () => {
    data.answers = { ...answers, "/api/checks?node=host1": [] }
    expect(renderToStaticMarkup(<IssuePage issueRef="L1" tick={0} />)).not.toContain("#/checks")
  })
})
