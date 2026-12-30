import { describe, expect, it, vi } from "vitest"
import { beatTitle, checkHref, checkRefFromHash, fetchChanges, fetchCheck, fetchChecks, filterChecks, pauseCheck, resumeCheck, sortChecks, uptimeText, type CheckRow } from "@/lib/checks"

const row = (node: string, id: string, over: Partial<CheckRow> = {}): CheckRow => ({
  ref: `${node}/${id}`,
  node,
  nodeName: node,
  id,
  type: "tcp",
  target: `${node}.example.org:22`,
  origin: "config",
  state: "up",
  affectsNode: false,
  beats: [],
  uptime: { "24h": { ratio: null, counted: 0 }, "30d": { ratio: null, counted: 0 }, "1y": { ratio: null, counted: 0 } },
  rule: "none",
  ...over,
})

const refs = (rows: CheckRow[]) => rows.map((r) => r.ref)

describe("sortChecks", () => {
  it("puts down first, then unknown, up and paused", () => {
    const rows = [row("host1", "a", { state: "paused" }), row("host1", "b"), row("host1", "c", { state: "unknown" }), row("host1", "d", { state: "down" })]
    expect(refs(sortChecks(rows))).toEqual(["host1/d", "host1/c", "host1/b", "host1/a"])
  })
  it("breaks ties by node, then id, without changing its input", () => {
    const rows = [row("host2", "a"), row("host1", "web"), row("host1", "db")]
    expect(refs(sortChecks(rows))).toEqual(["host1/db", "host1/web", "host2/a"])
    expect(refs(rows)).toEqual(["host2/a", "host1/web", "host1/db"])
  })
})

describe("filterChecks", () => {
  const rows = [
    row("host1", "web", { state: "down", target: "https://Files.example.org/status" }),
    row("host2", "db", { state: "up", origin: "map", nodeName: "Heron" }),
    row("host3", "tls", { state: "paused" }),
    row("host4", "new", { state: "unknown" }),
  ]
  it("keeps the checks of each filter", () => {
    expect(refs(filterChecks(rows, "all", ""))).toEqual(refs(rows))
    expect(refs(filterChecks(rows, "down", ""))).toEqual(["host1/web"])
    expect(refs(filterChecks(rows, "up", ""))).toEqual(["host2/db"])
    expect(refs(filterChecks(rows, "paused", ""))).toEqual(["host3/tls"])
    expect(refs(filterChecks(rows, "explicit", ""))).toEqual(["host1/web", "host3/tls", "host4/new"])
    expect(refs(filterChecks(rows, "map", ""))).toEqual(["host2/db"])
  })
  it("searches node, node name, id and target, ignoring case", () => {
    expect(refs(filterChecks(rows, "all", "files.EXAMPLE"))).toEqual(["host1/web"])
    expect(refs(filterChecks(rows, "all", "heron"))).toEqual(["host2/db"])
    expect(refs(filterChecks(rows, "all", "HOST3"))).toEqual(["host3/tls"])
    expect(refs(filterChecks(rows, "all", " new "))).toEqual(["host4/new"])
    expect(refs(filterChecks(rows, "up", "web"))).toEqual([])
  })
})

describe("uptimeText", () => {
  const u = (ratio: number | null) => uptimeText({ ratio, counted: 100 })
  it("says no data for a range the row lacks", () => {
    expect(uptimeText(undefined)).toBe("no data")
  })
  it("writes a percentage with at most two decimals", () => {
    expect(u(null)).toBe("no data")
    expect(u(0.9995)).toBe("99.95%")
    expect(u(1)).toBe("100%")
    expect(u(0.991)).toBe("99.1%")
    expect(u(0)).toBe("0%")
  })
  it("never rounds a failure up to 100%", () => {
    expect(u(0.999999)).toBe("99.99%")
  })
})

describe("checkRefFromHash", () => {
  it("reads node and id", () => {
    expect(checkRefFromHash("#/checks/host1/web")).toBe("host1/web")
    expect(checkRefFromHash("#/checks/host1/web%20ui")).toBe("host1/web ui")
  })
  it("is null for the list and anything else", () => {
    for (const h of ["", "#/checks", "#/checks?node=host1", "#/checks/new", "#/checks/host1/", "#/issues/L1", "#/checks/%E0%A4%A/web"])
      expect(checkRefFromHash(h)).toBeNull()
  })
  it("checkRefFromHash ignores the query", () => {
    expect(checkRefFromHash("#/checks/host1/web?state=down")).toBe("host1/web")
    expect(checkRefFromHash("#/checks/host1/web?")).toBe("host1/web")
  })
})

describe("checkHref", () => {
  it("checkHref keeps the filter query", () => {
    expect(checkHref({ node: "host1", id: "web ui" })).toBe("#/checks/host1/web%20ui")
    expect(checkHref({ node: "host1", id: "web" }, "state=down")).toBe("#/checks/host1/web?state=down")
  })
})

describe("beatTitle", () => {
  const at = new Date(2026, 11, 24, 10, 2).toISOString()
  it("gives time, outcome, latency and error", () => {
    expect(beatTitle({ t: at, s: "down", latencyMs: 5001, err: "timeout" })).toBe("Thu 24 Dec 10:02, down, 5001 ms, timeout")
  })
  it("leaves out what a beat does not have", () => {
    expect(beatTitle({ t: at, s: "paused" })).toBe("Thu 24 Dec 10:02, paused")
  })
})

describe("fetchChecks", () => {
  const answer = (status: number, body: unknown) => vi.fn(async () => new Response(JSON.stringify(body), { status }))
  it("reads every check, or those of one node", async () => {
    const f = answer(200, [row("host1", "web")])
    expect(refs(await fetchChecks(f))).toEqual(["host1/web"])
    await fetchChecks(f, "host 1")
    expect(f.mock.calls.map((c) => (c as unknown[])[0])).toEqual(["/api/checks", "/api/checks?node=host%201"])
  })
  it("passes on the server's message", async () => {
    await expect(fetchChecks(answer(503, { error: "checks are off" }))).rejects.toThrow("checks are off")
  })
})

describe("filterChecks with a node", () => {
  const rows = [row("host1", "web"), row("host10", "web"), row("host2", "db", { target: "host1.example.org:5432" })]

  it("keeps only the checks of exactly that node", () => {
    expect(refs(filterChecks(rows, "all", "", "host1"))).toEqual(["host1/web"])
  })
  it("still applies the search and the filter", () => {
    expect(refs(filterChecks(rows, "all", "db", "host1"))).toEqual([])
    expect(refs(filterChecks(rows, "down", "", "host1"))).toEqual([])
    expect(refs(filterChecks(rows, "all", "host1", null))).toEqual(["host1/web", "host10/web", "host2/db"])
  })
})

describe("check requests", () => {
  const answering = (status: number, body: unknown) => vi.fn(async () => new Response(status === 204 ? null : JSON.stringify(body), { status }))
  const as = (f: ReturnType<typeof answering>) => f as unknown as typeof fetch
  const sent = (f: ReturnType<typeof answering>) => f.mock.calls[0] as unknown as [string, RequestInit]

  it("asks for one check over a range, its changes, and pauses and resumes it", async () => {
    let f = answering(200, {})
    await fetchCheck(as(f), "host 1/web", "7d")
    expect(sent(f)[0]).toBe("/api/checks/host%201/web?range=7d")
    f = answering(200, [])
    await fetchChanges(as(f), "host1/web", "2026-12-24T10:00:00Z")
    expect(sent(f)[0]).toBe("/api/checks/host1/web/changes?before=2026-12-24T10%3A00%3A00Z")
    f = answering(200, {})
    await pauseCheck(as(f), "host1/web", { until: "", note: "x" })
    expect(sent(f)[1].method).toBe("POST")
    expect(sent(f)[1].body).toBe('{"until":"","note":"x"}')
    f = answering(204, null)
    await resumeCheck(as(f), "host1/web")
    expect(sent(f)[1].method).toBe("DELETE")
  })
  it("passes on the server's message", async () => {
    await expect(resumeCheck(as(answering(404, { error: "no such check" })), "host1/web")).rejects.toThrow("no such check")
  })
})
