import { describe, expect, it } from "vitest"
import { PAID_CAP_MESSAGE, aliasNotes, allowQuestion, candidates, capNote, checkTarget, formOf, hostOf, isAllowed, move, needsWriteConfirm, rowOf, type TargetView } from "@/lib/ai"

const ctx = { hasKey: true, typedKey: false, pinned: true }
const view = (id: string, type: string, extra: Partial<TargetView> = {}): TargetView => ({ id, source: "db", hidden: false, config: { type }, apiKeySet: false, sshKeySet: false, ...extra })

describe("checkTarget", () => {
  it("refuses enabling a paid target with cap 0", () => {
    const f = { ...formOf({ type: "anthropic", enabled: true, api: { model: "model-a" } }) }
    expect(checkTarget("anthropic", f, ctx)).toEqual({ field: "daily_cap_usd", message: PAID_CAP_MESSAGE })
    f.daily_cap_usd = "5"
    expect(checkTarget("anthropic", f, ctx)).toBeNull()
  })
  it("does not ask a disabled target for a cap, and never asks ollama", () => {
    expect(checkTarget("anthropic", formOf({ type: "anthropic", api: { model: "m" } }), ctx)).toBeNull()
    expect(checkTarget("ollama", formOf({ type: "ollama", enabled: true, api: { model: "m", endpoint: "http://127.0.0.1:11434" } }), ctx)).toBeNull()
  })
  it("treats openai-compatible as paid only with a price", () => {
    const f = formOf({ type: "openai-compatible", enabled: true, api: { model: "m", endpoint: "https://llm.example.net/v1" } })
    expect(checkTarget("openai-compatible", f, ctx)).toBeNull()
    f.api_in_usd_per_mtok = "1"
    expect(checkTarget("openai-compatible", f, ctx)?.field).toBe("daily_cap_usd")
  })
  it("wants a key, a command and a pinned host for an enabled ssh-agent", () => {
    const f = formOf({ type: "ssh-agent", enabled: true, ssh: { host: "host1.example.net", command: "/bin/run" } })
    expect(checkTarget("ssh-agent", f, { ...ctx, hasKey: false })?.field).toBe("key")
    expect(checkTarget("ssh-agent", f, { ...ctx, pinned: false })?.field).toBe("pin")
    expect(checkTarget("ssh-agent", f, ctx)).toBeNull()
  })
  it("rejects a bad number, duration and endpoint", () => {
    expect(checkTarget("anthropic", { ...formOf({}), daily_cap_usd: "-1" }, ctx)?.field).toBe("daily_cap_usd")
    expect(checkTarget("anthropic", { ...formOf({}), timeout: "soon" }, ctx)?.field).toBe("timeout")
    expect(checkTarget("anthropic", { ...formOf({}), api_endpoint: "ftp://x" }, ctx)?.field).toBe("api_endpoint")
  })
})

describe("cap note", () => {
  it("says the cap cannot be enforced for ssh-agent and unmetered targets", () => {
    for (const t of ["ssh-agent", "ollama", "openai-compatible", "webhook", "mqtt"]) expect(capNote(t, formOf({}))).toContain("cannot be enforced")
    expect(capNote("anthropic", formOf({}))).toBeNull()
    expect(capNote("openai-compatible", { ...formOf({}), api_in_usd_per_mtok: "2" })).toBeNull()
  })
})

describe("tools", () => {
  it("asks for confirmation only when read-write is newly chosen", () => {
    expect(needsWriteConfirm("read", "read-write")).toBe(true)
    expect(needsWriteConfirm("off", "read-write")).toBe(true)
    expect(needsWriteConfirm("read-write", "read-write")).toBe(false)
    expect(needsWriteConfirm("read-write", "read")).toBe(false)
  })
})

describe("rowOf", () => {
  it("keeps what the form does not know and drops other sections", () => {
    const base = { type: "ssh-agent", ssh: { host: "h", key_env: "secret:ai.t.ssh_key", pinned_host: "line" }, api: { model: "x" } }
    const row = rowOf("ssh-agent", base, { ...formOf(base), ssh_host: "host2.example.net", ssh_port: "2222" })
    expect(row).toEqual({ type: "ssh-agent", ssh: { host: "host2.example.net", port: 2222, key_env: "secret:ai.t.ssh_key", pinned_host: "line" } })
  })
  it("leaves tools out for read and writes read-write", () => {
    expect(rowOf("anthropic", {}, { ...formOf({}), api_model: "m" }).api).toEqual({ model: "m" })
    expect(rowOf("anthropic", {}, { ...formOf({}), api_model: "m", api_tools: "read-write" }).api).toEqual({ model: "m", tools: "read-write" })
  })
})

describe("allowlist", () => {
  it("finds the provider host and a custom one", () => {
    expect(hostOf("openai", formOf({}))).toBe("api.openai.com")
    expect(hostOf("openai-compatible", formOf({ api: { endpoint: "https://LLM.example.net:8443/v1" } }))).toBe("llm.example.net")
    expect(hostOf("ssh-agent", formOf({}))).toBe("")
  })
  it("proposes a host that is not listed, never silently", () => {
    expect(isAllowed("api.openai.com", ["api.anthropic.com"])).toBe(false)
    expect(isAllowed("API.openai.com", ["api.openai.com"])).toBe(true)
    expect(allowQuestion("api.openai.com")).toBe("Add api.openai.com to network.allow?")
  })
})

describe("task lists", () => {
  it("moves within bounds", () => {
    expect(move(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"])
    expect(move(["a", "b"], 0, -1)).toEqual(["a", "b"])
  })
  it("offers smart-review no webhook target and no hidden or broken one", () => {
    const targets = [view("h1", "ssh-agent"), view("w1", "webhook"), view("c1", "anthropic"), view("c2", "anthropic", { hidden: true }), view("c3", "openai", { error: "bad" })]
    const accepts = ["ssh-agent", "anthropic", "openai", "ollama", "openai-compatible", "openrouter"]
    expect(candidates(targets, accepts, ["h1"]).map((t) => t.id)).toEqual(["c1"])
  })
})

describe("alias note", () => {
  const val = (source: string, value: unknown, extra = {}) => ({ source, value, ...extra })
  it("names the old key when it is the source", () => {
    const n = aliasNotes({ "triage.min_interval": val("file", "10m", { filePath: "triage.min_interval" }), "ai.tasks.triage.min_interval": val("file", "10m") })
    expect(n["ai.tasks.triage.min_interval"]).toContain("old name triage.min_interval")
  })
  it("says nothing when the old key is at its default or the values differ", () => {
    expect(aliasNotes({ "triage.min_interval": val("default", "5m"), "ai.tasks.triage.min_interval": val("default", "5m") })).toEqual({})
    expect(aliasNotes({ "triage.min_interval": val("file", "10m"), "ai.tasks.triage.min_interval": val("db", "3m") })).toEqual({})
  })
})
