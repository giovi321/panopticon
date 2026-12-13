import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { VerdictChip, verdictText, DiskVerdict, SmartReviewBlock } from "@/smart-drive"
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
    expect(html("replace_now")).toContain("text-blaze")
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

describe("review block", () => {
  const review = { id: 4, node: "host1", component: "disk-a", trigger: "test", state: "done", verdict: "replace_soon", confidence: "medium", summary: "Pending sectors grew.", reasons: [{ signal: "Current_Pending_Sector", evidence: "8, was 0", weight: "major" }], arrayRisk: "reduced", actions: ["Replace the drive"], createdAt: "2026-12-01T10:00:00Z", costUsd: 0.02 }
  it("shows verdict, summary, reasons and actions", () => {
    const out = renderToStaticMarkup(<SmartReviewBlock review={review} />)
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
