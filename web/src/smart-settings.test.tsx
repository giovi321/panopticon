import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, type Me } from "@/lib/role"
import { SmartHostView, SmartHostsPage, olderThanMin, UPDATE_LINE, OFF_LINE, CHECK_STEPS, leftOutLine, reviewTargetLine, type SmartHost } from "@/smart-settings"

const text = (el: React.ReactElement) => renderToStaticMarkup(el).replaceAll("&#x27;", "'").replaceAll("&quot;", '"')
const snippet = 'smart_tests:\n  enabled: true\n  type: long\n  disks: arrays\n  arrays:\n    - md0\n  schedule:\n    every: monthly\n    day: 15\n    window: "01:00-05:00"\n'

const base: SmartHost = { node: "host1", name: "host1", feature: false, groups: [], diskCount: 2, setup: {} }
const running: SmartHost = {
  ...base,
  agentVersion: "v1.7.0",
  feature: true,
  schedule: { enabled: true, type: "long", every: "monthly", day: 15, window: "01:00-05:00", disks: "arrays", arrays: ["md0"] },
  lastRun: { runId: "r1", startedAt: "2026-11-15T01:00:00Z", endedAt: "2026-11-16T09:00:00Z", counts: { passed: 3, failed: 1 } },
  nextRun: "2026-12-15T01:00:00Z",
  lastError: "smartctl not found",
  run: { enabled: true, runId: "r2", runState: "running", disks: [{ component: "disk-abc123", device: "sda", state: "testing", progress: 40 }, { component: "disk-def456", device: "sdb", state: "waiting" }] },
  groups: [{ name: "md0", firstCycleDone: true }, { name: "tank", firstCycleDone: false }],
  setup: {},
}

describe("SMART host rows", () => {
  it("shows the schedule, last and next run, the run in progress, the runner error and each group", () => {
    const out = text(<SmartHostView row={running} />)
    expect(out).toContain("1.7.0")
    expect(out).toContain("monthly")
    expect(out).toContain("01:00-05:00")
    expect(out).toContain("md0")
    expect(out).toContain("passed 3")
    expect(out).toContain("failed 1")
    expect(out).toMatch(/font-bold text-blaze[^>]*>(<!-- -->)?failed 1/)
    expect(out).not.toContain("first full cycle:")
    expect(out).toContain("smartctl not found")
    expect(out).toContain("sda")
    expect(out).toContain("40 %")
    expect(out).toContain("sdb")
    expect(out).toContain("first full cycle done")
    expect(out).toContain("first full cycle not yet")
    expect(out).toContain(">Run now</button>")
    expect(out).not.toContain(UPDATE_LINE)
    expect(out).not.toContain("Check it works")
  })
  it("draws Run now for an administrator and for sign-in off, not for a viewer or before /api/me answers", () => {
    const as = (me: Me | undefined) => text(<MeContext.Provider value={me}><SmartHostView row={running} /></MeContext.Provider>)
    expect(as({ name: "alex", method: "local", role: "admin" })).toContain(">Run now</button>")
    expect(as(null)).toContain(">Run now</button>")
    const viewer = as({ name: "sam", method: "local", role: "viewer" })
    expect(viewer).not.toContain("Run now")
    expect(viewer).toContain("md0")
    expect(as(undefined)).not.toContain("Run now")
  })
  it("tells an agent older than 1.7.0 to update, with the command and the version", () => {
    const out = text(<SmartHostView row={{ ...base, agentVersion: "v1.6.0", setup: { reason: "update", version: "v1.6.0" } }} />)
    expect(out).toContain("Update the agent to 1.7.0 or later")
    expect(UPDATE_LINE).toBe("Update the agent to 1.7.0 or later")
    expect(out).toContain("server-status update")
    expect(out).toContain("v1.6.0")
    expect(out).not.toContain(">Run now</button>")
  })
  it("gives a 1.7.0 agent without the feature a copyable snippet with day 15 and the config path", () => {
    const out = text(<SmartHostView row={{ ...base, agentVersion: "v1.7.0", setup: { reason: "snippet", snippet, configPath: "/etc/server-status/config.yaml" } }} />)
    expect(out).toContain("disks: arrays")
    expect(out).toContain("day: 15")
    expect(out).toContain("/etc/server-status/config.yaml")
    expect(out).toContain("Copy")
    expect(out).not.toContain(UPDATE_LINE)
  })
  it("says to turn on the panopticon section when there is no manifest", () => {
    const out = text(<SmartHostView row={{ ...base, setup: { reason: "panopticon_off" } }} />)
    expect(out).toContain(OFF_LINE)
    expect(OFF_LINE).toContain("panopticon")
  })
  it("a config with smart_tests on an agent older than 1.7.0 says update, not set up", () => {
    const row: SmartHost = {
      ...base,
      agentVersion: "v1.6.0",
      feature: false,
      schedule: { enabled: true, type: "long", every: "monthly", day: 15, window: "01:00-05:00" },
      setup: { reason: "update", version: "v1.6.0" },
    }
    const out = text(<SmartHostView row={row} />)
    expect(out).toContain(UPDATE_LINE)
    expect(out).not.toContain("day: 15")
    expect(out).not.toContain(">Run now</button>")
    expect(out).not.toContain("Add this to the agent")
  })
  it("adds Check it works under a host that does not run tests yet, with the steps from the design", () => {
    const out = text(<SmartHostView row={{ ...base, setup: { reason: "update", version: "v1.6.0" } }} />)
    expect(out).toContain("Check it works")
    expect(CHECK_STEPS).toEqual([
      "Run server-status smart-tests plan on the host and expect every disk listed with its group",
      "After a restart the host shows here with its schedule",
      '"Run now" with a short test on one disk gives a result within minutes',
    ])
    expect(out).toContain("server-status smart-tests plan")
    expect(out).toContain("expect every disk listed with its group")
    expect(out).toContain("After a restart the host shows here with its schedule")
    expect(out).toContain("gives a result within minutes")
  })
})

describe("run in progress", () => {
  it("shows the disks of a run only while it is running", () => {
    const done: SmartHost = { ...running, run: { enabled: true, runId: "r2", runState: "finished", disks: [{ component: "disk-abc123", device: "sda", state: "finished", result: "passed" }] } }
    const out = text(<SmartHostView row={done} />)
    expect(out).not.toContain("sda finished")
    expect(out).toMatch(/Run in progress<\/dt><dd[^>]*><span[^>]*>none/)
    expect(text(<SmartHostView row={running} />)).toContain("sda testing 40 %")
  })
})

describe("update fallback", () => {
  it("says update for an agent older than 1.7.0 even when the server gave no reason", () => {
    const row: SmartHost = { ...base, agentVersion: "v1.6.0", feature: false, schedule: { enabled: true, type: "long", every: "monthly", day: 15 }, setup: {} }
    const out = text(<SmartHostView row={row} />)
    expect(out).toContain(UPDATE_LINE)
    expect(out).not.toContain("day 15")
  })
  it("compares versions by number", () => {
    expect(olderThanMin("v1.6.0")).toBe(true)
    expect(olderThanMin("1.10.0")).toBe(false)
    expect(olderThanMin("v1.7.0")).toBe(false)
    expect(olderThanMin("")).toBe(false)
  })
})

describe("SMART page", () => {
  it("counts the hosts left out in one line", () => {
    expect(leftOutLine(0)).toBe("")
    expect(leftOutLine(1)).toBe("1 host without SMART disks is not listed")
    expect(leftOutLine(3)).toBe("3 hosts without SMART disks are not listed")
    const out = text(<SmartHostsPage hosts={[running]} leftOut={3} review={{ text: "x" }} />)
    expect(out).toContain("3 hosts without SMART disks are not listed")
  })
  it("says so when no host reports SMART disks", () => {
    expect(text(<SmartHostsPage hosts={[]} leftOut={2} review={{ text: "x" }} />)).toContain("No host reports SMART disks")
  })
})

describe("SMART review target", () => {
  const tgt = (id: string, type: string) => ({ id, source: "db" as const, hidden: false, config: { type }, apiKeySet: false, sshKeySet: false })
  it("says there is no target, with the way to set one", () => {
    expect(reviewTargetLine(null, []).text).toBe("No target for SMART reviews")
    expect(reviewTargetLine({ task: "smart-review", targets: [], saved: false, accepts: [] }, []).text).toBe("No target for SMART reviews")
    expect(text(<SmartHostsPage hosts={[running]} leftOut={0} review={reviewTargetLine(null, [])} />)).toContain('href="#/settings/ai-tasks"')
  })
  it("says the cap share cannot be enforced on an unmetered target", () => {
    const r = reviewTargetLine({ task: "smart-review", targets: ["claudecode"], saved: true, accepts: [] }, [tgt("claudecode", "ssh-agent")])
    expect(r.text).toContain("claudecode")
    expect(r.note).toContain("cannot be enforced")
  })
  it("has no note for a metered target", () => {
    const r = reviewTargetLine({ task: "smart-review", targets: ["claudeapi"], saved: true, accepts: [] }, [tgt("claudeapi", "anthropic")])
    expect(r.note).toBeUndefined()
  })
})
