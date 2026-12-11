import { describe, expect, it } from "vitest"
import { groups, inTrouble, summary, upFor, type Container, type ContainersData } from "@/lib/containers"

function c(name: string, over: Partial<Container> = {}): Container {
  return {
    id: `h.${name}`, name, state: "up", docker: "running", health: "", restarting: false, image: "img", update: null,
    restartCount: null, exitCode: null, detail: "", issues: 0, foldedInto: null, ...over,
  }
}

const data: ContainersData = {
  hosts: [
    {
      id: "h", name: "h", state: "up",
      stacks: [
        { id: "h.stack.web", name: "web", state: "up", stack: "up", total: 2, running: 2, unhealthy: 0, detail: "", issues: 0, foldedInto: null,
          containers: [c("web-app-1"), c("web-db-1")] },
        { id: "h.stack.arrs", name: "arrs", state: "up", stack: "degraded", total: 2, running: 1, unhealthy: 0, detail: "", issues: 0, foldedInto: null,
          containers: [c("paperless"), c("gitea", { restarting: true, docker: "restarting", detail: "restarting" })] },
      ],
      containers: [c("certbot", { state: "unknown", docker: "exited", detail: "exited (0)" })],
    },
  ],
}

describe("containers", () => {
  it("puts groups with trouble first, the troubled container first", () => {
    const g = groups(data)
    expect(g.map((x) => x.key)).toEqual(["h.stack.arrs", "h.stack.web", "h/loose"])
    expect(g[0].containers[0].name).toBe("gitea")
    expect(g[0].trouble).toBe(1)
    expect(g[2].trouble).toBe(0) // a stopped one-shot is not trouble
  })

  it("summarises a group", () => {
    const g = groups(data)
    expect(summary(g[0])).toBe("1 of 2 running, 1 restarting")
    expect(summary(g[1])).toBe("2 containers, all running")
    expect(summary(g[2])).toBe("1 stopped")
    expect(summary({ ...g[1], host: { ...g[1].host, state: "down" }, containers: g[1].containers.map((c) => ({ ...c, state: "unknown" as const })) })).toBe(
      "2 containers, state unknown, host down",
    )
  })

  it("reads trouble and up time", () => {
    expect(inTrouble(c("x", { health: "unhealthy" }))).toBe(true)
    expect(inTrouble(c("x", { state: "unknown", detail: "gone", goneSince: "2026-12-08T10:00:00Z" }))).toBe(false)
    const now = Date.parse("2026-12-08T10:00:00Z")
    expect(upFor("2026-12-08T09:59:20Z", now)).toBe("40 s")
    expect(upFor("2026-12-08T07:00:00Z", now)).toBe("3 h")
    expect(upFor("2026-11-27T10:00:00Z", now)).toBe("11 d")
    expect(upFor(undefined, now)).toBe("")
  })
})
