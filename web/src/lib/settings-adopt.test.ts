import { describe, expect, it } from "vitest"
import { fileSettings } from "@/lib/settings-adopt"
import type { ConfigDoc, ConfigValue, SchemaKey } from "@/lib/config"

const key = (path: string, over: Partial<SchemaKey> = {}): SchemaKey => ({ path, section: "general", label: path, type: "string", class: "hot", secret: false, ...over })
const val = (source: ConfigValue["source"], over: Partial<ConfigValue> = {}): ConfigValue => ({ value: "x", source, restartPending: false, overridden: false, ...over })

describe("fileSettings", () => {
  it("counts adoptable file settings and the ones already copied", () => {
    const keys = [key("a"), key("b"), key("listen", { class: "bootstrap" }), key("c_env", { secret: true }), key("auth.mode", { type: "enum" }), key("d")]
    const doc: ConfigDoc = {
      values: { a: val("file"), b: val("file", { overridden: true }), listen: val("file"), c_env: val("file"), "auth.mode": val("file", { value: "none" }), d: val("db") },
      secrets: {},
      lists: {
        channels: [
          { id: "tg", source: "file", hidden: false },
          { id: "tg", source: "db", hidden: true },
          { id: "n8n", source: "file", hidden: false },
        ],
        "ai.targets": [{ id: "claudecode", source: "file", hidden: false }],
      },
      secretsAvailable: true,
      secretsReason: "",
    }
    expect(fileSettings(doc, keys)).toEqual({ total: 4, copied: 2 })
  })

  it("counts an alias pair once and as copied when its pair holds the stored copy", () => {
    const keys = [key("triage.max_bundle_bytes"), key("ai.tasks.triage.max_bundle_bytes"), key("triage.min_interval"), key("ai.tasks.triage.min_interval")]
    const doc: ConfigDoc = {
      values: {
        // copied: the new name reports the file source but not the stored row
        "triage.max_bundle_bytes": val("file", { overridden: true }),
        "ai.tasks.triage.max_bundle_bytes": val("file"),
        // not copied: neither name holds a stored row
        "triage.min_interval": val("file"),
        "ai.tasks.triage.min_interval": val("file"),
      },
      secrets: {},
      lists: {},
      secretsAvailable: true,
      secretsReason: "",
    }
    expect(fileSettings(doc, keys)).toEqual({ total: 2, copied: 1 })
    doc.values["ai.tasks.triage.min_interval"] = val("file", { overridden: true })
    expect(fileSettings(doc, keys)).toEqual({ total: 2, copied: 2 })
  })
})
