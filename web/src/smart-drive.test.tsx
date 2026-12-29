import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { VerdictChip, verdictText, DiskVerdict, SmartReviewBlock, reviewOrb, buildMatrix, shortValue, age, atLimit, SmartTestLine, SmartDriveBlock, TRIGGER_WORD, VerdictsContext, diskOfItem, splitReviews } from "@/smart-drive"
import { Health, PhysicalSheet, FlatDisks } from "@/storage-rows"
import { DEFAULT_COLUMNS, columnsOf, hashWantsSmart, parseStorageHash, smartHash, type StorageRow } from "@/lib/storage"
import { sortDisks, type Disk } from "@/lib/disks"
import { physicalView } from "@/lib/storage"
import type { StorageHost } from "@/lib/storage"

const html = (v?: string | null) => renderToStaticMarkup(<VerdictChip verdict={v} />)

const disk = (id: string, score: number, verdict?: string): Disk => ({
  id,
  host: "host1",
  hostName: "host1",
  hostState: "up",
  name: id,
  model: "Model A",
  serial: id.toUpperCase(),
  rotation: "7200",
  ssd: false,
  score,
  reasons: [],
  failed: null,
  temperature: null,
  powerOnHours: null,
  wearPercent: null,
  spare: null,
  capacityBytes: null,
  selfTest: null,
  scoreItem: `${id}/disk_health_score`,
  verdict,
})

describe("verdict chip", () => {
  it("renders nothing for healthy, none or an unknown word", () => {
    expect(html("healthy")).toBe("")
    expect(html(undefined)).toBe("")
    expect(html(null)).toBe("")
    expect(html("")).toBe("")
    expect(html("bogus")).toBe("")
  })
  it("words the three that show", () => {
    expect(html("watch")).toContain(">watch<")
    expect(html("watch")).toContain("text-ink-2")
    expect(html("replace_soon")).toContain(">replace soon<")
    expect(html("replace_soon")).toContain("text-ochre")
    expect(html("replace_now")).toContain(">replace now<")
    // critical is a solid plate in the sans cut, as the critical badge is
    expect(html("replace_now")).toContain("bg-blaze")
    expect(html("replace_now")).toContain("text-surface")
    expect(html("replace_now")).not.toContain("font-mono")
    expect(html("replace_soon")).not.toContain("bg-blaze")
  })
  it("keeps the verdict word for a screen reader without colour", () => {
    expect(verdictText("replace_now")).toBe("replace now")
    expect(verdictText("healthy")).toBe("")
  })
  it("shows no chip in the disk cell of a healthy disk", () => {
    expect(renderToStaticMarkup(<DiskVerdict d={disk("disk-a", 90, "healthy")} />)).toBe("")
    expect(renderToStaticMarkup(<DiskVerdict d={disk("disk-a", 90)} />)).toBe("")
    expect(renderToStaticMarkup(<DiskVerdict d={disk("disk-a", 90, "watch")} />)).toContain("watch")
  })
})

describe("disks card order", () => {
  it("puts replace now first, before the score", () => {
    const list = [disk("disk-a", 20), disk("disk-b", 95, "replace_now"), disk("disk-c", 40, "replace_soon"), disk("disk-d", 10, "replace_now")]
    expect(sortDisks(list).map((d) => d.id)).toEqual(["disk-d", "disk-b", "disk-a", "disk-c"])
  })
  it("keeps the server order when no disk is replace now, and does not change the input", () => {
    const list = [disk("disk-a", 20), disk("disk-b", 40, "watch")]
    const copy = [...list]
    expect(sortDisks(list).map((d) => d.id)).toEqual(["disk-a", "disk-b"])
    expect(list).toEqual(copy)
  })
})

describe("physical drive rows", () => {
  it("carry the verdict of the disk", () => {
    const host = { node: "host1", name: "host1", kind: "host", stacks: [], disks: [disk("disk-a", 80, "replace_soon")] } as unknown as StorageHost
    const v = physicalView(host, [])
    expect(v.drives[0].verdict).toBe("replace_soon")
  })
})

const text = (html: string) => html.replace(/<[^>]+>/g, "")

describe("review block", () => {
  const review = { id: 4, node: "host1", component: "disk-a", trigger: "test", state: "done", verdict: "replace_soon", confidence: "medium", summary: "Pending sectors grew.", reasons: [{ signal: "Current_Pending_Sector", evidence: "8, was 0", weight: "major" }], arrayRisk: "reduced", actions: ["Replace the drive"], createdAt: "2026-12-01T10:00:00Z", costUsd: 0.02 }
  it("shows verdict, summary, reasons and actions", () => {
    const out = text(renderToStaticMarkup(<SmartReviewBlock review={review} />))
    expect(out).toContain("replace soon")
    expect(out).toContain("Pending sectors grew.")
    expect(out).toContain("Current_Pending_Sector")
    expect(out).toContain("Replace the drive")
    expect(out).toContain("medium")
  })
  it("says a failed review failed, without a verdict chip", () => {
    const out = renderToStaticMarkup(<SmartReviewBlock review={{ ...review, state: "failed", verdict: undefined, reasons: undefined, actions: undefined }} />)
    expect(out).toContain("failed")
  })
})

describe("review orb", () => {
  it("shows the agent's state for each review state", () => {
    expect(reviewOrb("done")).toBe("answered")
    expect(reviewOrb("pending")).toBe("thinking")
    expect(reviewOrb("failed")).toBe("failed")
    expect(reviewOrb("deferred")).toBe("idle")
    expect(reviewOrb(undefined)).toBe("idle")
  })
  it("puts the orb on the review block", () => {
    const r = { id: 1, node: "host1", component: "disk-a", trigger: "manual", state: "done", verdict: "healthy" }
    expect(renderToStaticMarkup(<SmartReviewBlock review={r} />)).toContain('data-state="answered"')
  })
})

describe("evidence", () => {
  const base = { id: 1, node: "host1", component: "disk-a", trigger: "manual", state: "done", verdict: "watch" }
  it("splits the signals that decide the verdict from the other readings", () => {
    const out = text(renderToStaticMarkup(<SmartReviewBlock review={{ ...base, reasons: [{ signal: "Reported_Uncorrect", evidence: "0", weight: "major" }, { signal: "Temperature_Celsius", evidence: "46 C", weight: "minor" }] }} />))
    expect(out).toContain("Decides the verdict")
    expect(out).toContain("Other readings")
    expect(out.indexOf("Reported_Uncorrect")).toBeLessThan(out.indexOf("Temperature_Celsius"))
    expect(out).not.toContain(">major<")
  })
  it("has no group headings when every signal has the same weight", () => {
    const out = text(renderToStaticMarkup(<SmartReviewBlock review={{ ...base, reasons: [{ signal: "smart_status", evidence: "passed", weight: "major" }] }} />))
    expect(out).not.toContain("Decides the verdict")
    expect(out).toContain("smart_status")
  })
})

describe("signal matrix", () => {
  const r = (id: number, state: string, reasons?: { signal: string; evidence: string; weight?: string }[]) => ({ id, node: "host1", component: "disk-a", trigger: "test", state, verdict: "healthy", reasons, finishedAt: `2026-12-${10 + id}T10:00:00Z` })
  it("cuts a reading to what fits in a cell", () => {
    expect(shortValue("0, unchanged since 2026-12-16")).toBe("0")
    expect(shortValue("46 C now, lifetime max 52 C")).toBe("46 C")
    expect(shortValue("long test passed on 2026-12-21 with two clean runs")).toBe("long test passed…")
    expect(shortValue(undefined)).toBe("")
  })
  it("puts the oldest review left and marks what moved", () => {
    const m = buildMatrix([r(3, "done", [{ signal: "Temperature_Celsius", evidence: "46 C" }, { signal: "Reported_Uncorrect", evidence: "0", weight: "major" }]), r(2, "failed"), r(1, "done", [{ signal: "Temperature_Celsius", evidence: "48 C" }])], 4)
    expect(m.cols.map((c) => c.id)).toEqual([1, 2, 3])
    expect(m.rows[0].signal).toBe("Reported_Uncorrect")
    const t = m.rows.find((x) => x.signal === "Temperature_Celsius")!
    expect(t.cells).toEqual(["48 C", null, "46 C"])
    expect(t.changed).toEqual([false, false, true])
    expect(m.rows[0].cells[0]).toBe("")
  })
  it("keeps at most the asked number of reviews and skips pending ones", () => {
    const m = buildMatrix([r(5, "pending"), r(4, "done", []), r(3, "done", []), r(2, "done", [])], 2)
    expect(m.cols.map((c) => c.id)).toEqual([3, 4])
  })
})

describe("trail age and limits", () => {
  const now = Date.parse("2026-12-29T12:00:00Z")
  it("writes ages in trail-sign units", () => {
    expect(age("2026-12-29T11:48:00Z", now)).toBe("12 min")
    expect(age("2026-12-29T07:00:00Z", now)).toBe("5 h")
    expect(age("2026-12-23T12:00:00Z", now)).toBe("6 d")
    expect(age(undefined, now)).toBe("")
  })
  it("reads a limit upward, or downward for a score", () => {
    expect(atLimit({ limit: 55 }, 55)).toBe(true)
    expect(atLimit({ limit: 55 }, 54)).toBe(false)
    expect(atLimit({ limit: 80, low: true }, 78)).toBe(true)
    expect(atLimit({ limit: 80, low: true }, 100)).toBe(false)
  })
  it("puts the signal that moved first in its group", () => {
    const r = (id: number, ev: string) => ({ id, node: "h", component: "d", trigger: "test", state: "done", finishedAt: `2026-12-1${id}T00:00:00Z`, reasons: [{ signal: "A_one", evidence: "0", weight: "major" }, { signal: "B_two", evidence: ev, weight: "major" }] })
    const m = buildMatrix([r(2, "8"), r(1, "0")], 4)
    expect(m.rows.map((x) => x.signal)).toEqual(["B_two", "A_one"])
  })
})

describe("item to disk", () => {
  it("names the disk for the two items the panel covers", () => {
    expect(diskOfItem("disk-abc123/smart_verdict")).toBe("disk-abc123")
    expect(diskOfItem("disk-abc123/disk_health_score")).toBe("disk-abc123")
    expect(diskOfItem("disk-abc123/temperature")).toBe("")
    expect(diskOfItem("raid-md0/state")).toBe("")
  })
})

describe("test line", () => {
  it("writes the duration of a test", () => {
    const t = { id: 1, node: "host1", component: "disk-a", type: "long", result: "passed", startedAt: "2026-12-01T01:00:00Z", endedAt: "2026-12-01T03:05:00Z" }
    expect(renderToStaticMarkup(<SmartTestLine t={t} />)).toContain("2 h 5 min")
    expect(renderToStaticMarkup(<SmartTestLine t={{ ...t, endedAt: "2026-12-01T01:30:00Z" }} />)).toContain("30 min")
  })
})

describe("reviews of a disk", () => {
  const r = (id: number, state: string, verdict?: string) => ({ id, node: "host1", component: "disk-a", trigger: "test", state, verdict })
  it("keeps the last real verdict when a newer review is waiting or failed", () => {
    const s = splitReviews([r(3, "pending"), r(2, "done", "watch"), r(1, "done", "healthy")])
    expect(s.latest?.id).toBe(2)
    expect(s.newer?.id).toBe(3)
    expect(splitReviews([r(2, "done", "watch")]).newer).toBeUndefined()
    expect(splitReviews([r(2, "failed")]).latest).toBeUndefined()
  })
})

describe("past lists", () => {
  it("words the trigger of a review", () => {
    // PastReviews is internal to the block: the words are checked through the exported map
    expect(TRIGGER_WORD.test).toBe("after a test")
    expect(TRIGGER_WORD.manual).toBe("asked")
  })
})

describe("verdict on stack rows", () => {
  const row = (component: string): StorageRow => ({ id: "r1", type: "disk", label: "sda", depth: 0, component, score: 70, scoreLevel: "ok" }) as unknown as StorageRow
  const render = (component: string, verdict?: string) =>
    renderToStaticMarkup(
      <VerdictsContext.Provider value={new Map(verdict ? [[component, verdict]] : [])}>
        <Health row={row(component)} />
      </VerdictsContext.Provider>,
    )
  it("shows the chip of a disk with a replace soon verdict", () => {
    expect(render("disk-a", "replace_soon")).toContain("replace soon")
  })
  it("sets the chip beside the score, not under it", () => {
    const out = render("disk-a", "replace_soon")
    expect(out.indexOf("replace soon")).toBeLessThan(out.indexOf(">70<"))
    expect(out).not.toContain("mt-0.5 block")
  })
  it("shows nothing for healthy or for a disk without a verdict", () => {
    expect(render("disk-a", "healthy")).not.toContain("healthy")
    expect(render("disk-a")).not.toContain("rounded-sm border")
  })
})

describe("SMART tests of a drive", () => {
  const host = { node: "host1", name: "host1", kind: "host", state: "up", reported: true, complete: true, stacks: [], guests: [], servedTo: [], diskCount: 1, disks: [disk("disk-a", 80, "watch")] } as unknown as StorageHost
  const view = physicalView(host, [])
  const sheet = (openComponent: string | null) =>
    renderToStaticMarkup(
      <PhysicalSheet host={host} view={view} columns={columnsOf(DEFAULT_COLUMNS.desktop)} open onToggle={() => {}} onOpenStack={() => {}} indent={false} now={new Date()} openComponent={openComponent} />,
    )
  it("folds the block of a drive by default, with a disclosure button", () => {
    const out = sheet(null)
    expect(out).toContain('aria-expanded="false"')
    expect(out).not.toContain('<section aria-label="SMART tests"')
  })
  it("opens the block when the URL names the drive", () => {
    const out = sheet("disk-a")
    expect(out).toContain('aria-expanded="true"')
    expect(out).toContain('<section aria-label="SMART tests"')
  })
  it("does the same in the flat list of a host that does not report", () => {
    const flat = { ...host, reported: false } as StorageHost
    const out = renderToStaticMarkup(<FlatDisks host={flat} openComponent="disk-a" />)
    expect(out).toContain('aria-expanded="true"')
    expect(out).toContain('<section aria-label="SMART tests"')
    expect(renderToStaticMarkup(<FlatDisks host={flat} openComponent={null} />)).toContain('aria-expanded="false"')
  })
  it("names the block for a screen reader, and shows a load state", () => {
    expect(renderToStaticMarkup(<SmartDriveBlock node="host1" component="disk-a" tick={0} />)).toContain("SMART tests")
  })
  it("reaches the block by a hash that names the drive", () => {
    expect(smartHash("host1", "disk-a")).toBe("#/storage/host1/disk-a/smart")
    expect(hashWantsSmart("#/storage/host1/disk-a/smart")).toBe(true)
    expect(hashWantsSmart("#/storage/host1/disk-a")).toBe(false)
    expect(parseStorageHash("#/storage/host1/disk-a/smart")).toEqual({ node: "host1", component: "disk-a" })
    expect(parseStorageHash("#/storage/host1/disk-a")).toEqual({ node: "host1", component: "disk-a" })
  })
})
