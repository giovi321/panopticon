import { describe, expect, it } from "vitest"
import { COMPACT_NOTE, deleteQuestion, deletedText, keepsAll, retentionWord, rowsLabel, targets, type Store } from "@/data-retention"

const cv = (value: unknown) => ({ value, source: "default" as const, restartPending: false, overridden: false })
const store = (id: string, key: string | undefined, value: unknown): Store => ({ id, label: id, tables: [], rows: 0, bytes: 0, retentionKey: key, retention: key ? cv(value) : undefined })

describe("data and retention helpers", () => {
  it("words a retention", () => {
    expect(retentionWord("storage.retention.resolved_days", 400)).toBe("400 days")
    expect(retentionWord("storage.retention.notices_days", 0)).toBe("keep everything")
    expect(retentionWord("storage.snapshot.keep", 7)).toBe("7 kept")
    expect(retentionWord("history.retention", "168h0m0s")).toBe("7 d")
    expect(retentionWord("history.retention", "0s")).toBe("keep everything")
  })
  it("knows when a retention deletes nothing", () => {
    expect(keepsAll(store("notices", "storage.retention.notices_days", 0))).toBe(true)
    expect(keepsAll(store("issues", "storage.retention.resolved_days", 400))).toBe(false)
    expect(keepsAll(store("snapshots", "storage.snapshot.keep", 7))).toBe(false)
    expect(keepsAll(store("snapshots", "storage.snapshot.keep", 0))).toBe(true)
    expect(keepsAll(store("x", undefined, undefined))).toBe(true)
  })
  it("applies all to the stores whose retention deletes something, snapshots included", () => {
    const list = [store("issues", "storage.retention.resolved_days", 400), store("notices", "storage.retention.notices_days", 0), store("snapshots", "storage.snapshot.keep", 7)]
    expect(targets(list).map((s) => s.id)).toEqual(["issues", "snapshots"])
  })
  it("labels the count of the snapshots as files", () => {
    expect(rowsLabel(store("snapshots", "storage.snapshot.keep", 7))).toBe("Files")
    expect(rowsLabel(store("issues", "storage.retention.resolved_days", 1))).toBe("Rows")
    expect(deletedText({ id: "snapshots" }, 2)).toBe("2 files deleted")
    expect(deletedText({ id: "issues" }, 1)).toBe("1 row deleted")
  })
  it("says that reads wait during a compact", () => {
    expect(COMPACT_NOTE).toContain("pages and writes wait")
  })
})

describe("confirmation wording", () => {
  const s = (id: string, label: string, key: string, value: unknown): Store => ({ ...store(id, key, value), label })
  it("names the store and the age", () => {
    expect(deleteQuestion(s("issues", "Issues and events", "storage.retention.resolved_days", 400))).toBe("Delete issues and events older than 400 days? This cannot be undone.")
  })
  it("names the newest files kept for snapshots", () => {
    expect(deleteQuestion(s("snapshots", "Snapshots", "storage.snapshot.keep", 7))).toBe("Delete snapshots beyond the newest 7? This cannot be undone.")
  })
})
