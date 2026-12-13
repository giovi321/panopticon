import { describe, expect, it, vi } from "vitest"
import { PAID_CAP_MESSAGE, TOKENS_MESSAGE, aliasNotes, allowProposal, allowQuestion, applyToolsChoice, candidates, capNote, checkTarget, endpointKey, formOf, hostKeyChanged, hostOf, keyHint, keyWillClear, move, movedText, needsWriteConfirm, pinHostKey, reorderFocus, rowOf, saveTarget, type TargetView } from "@/lib/ai"

const ctx = { hasKey: true, typedKey: false, pinned: true }
const view = (id: string, type: string, extra: Partial<TargetView> = {}): TargetView => ({ id, source: "db", hidden: false, config: { type }, apiKeySet: false, sshKeySet: false, ...extra })

describe("checkTarget", () => {
  it("refuses enabling a paid target with cap 0", () => {
    const f = { ...formOf({ type: "anthropic", enabled: true, api: { model: "model-a" } }) }
    expect(checkTarget("anthropic", f, ctx)).toEqual({ field: "daily_cap_usd", message: PAID_CAP_MESSAGE })
    f.daily_cap_usd = "5"
    expect(checkTarget("anthropic", f, ctx)).toEqual({ field: "api_tokens_per_run", message: TOKENS_MESSAGE })
    f.api_tokens_per_run = "50000"
    expect(checkTarget("anthropic", f, ctx)).toBeNull()
  })
  it("does not ask a disabled paid target for tokens per run", () => {
    expect(checkTarget("anthropic", formOf({ type: "anthropic", enabled: false, daily_cap_usd: 5, api: { model: "m" } }), ctx)).toBeNull()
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
  it("words a missing key differently for a target that is already saved and on", () => {
    const f = formOf({ type: "ssh-agent", enabled: true, ssh: { host: "host1.example.net", command: "/bin/run" } })
    expect(checkTarget("ssh-agent", f, { ...ctx, hasKey: false })?.message).toBe("Generate a key before enabling")
    expect(checkTarget("ssh-agent", f, { ...ctx, hasKey: false, saved: true })?.message).toBe("No key: this target cannot connect. Generate a key")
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
  it("proposes a host name that is not listed, and nothing for one that is", () => {
    expect(allowProposal("api.openai.com", ["api.anthropic.com"])).toMatchObject({ entry: "api.openai.com" })
    expect(allowProposal("API.openai.com", ["api.openai.com."])).toBeNull()
    expect(allowQuestion("api.openai.com")).toBe("Add api.openai.com to network.allow?")
  })
  it("never proposes localhost: loopback is one address entry", () => {
    const p = allowProposal("localhost", [])
    expect(p?.entry).toBe("127.0.0.1")
    expect(p?.reason).toContain("single address")
    expect(allowProposal("localhost", ["localhost"])?.entry).toBe("127.0.0.1")
    expect(allowProposal("localhost", ["127.0.0.1"])).toBeNull()
  })
  it("proposes a loopback or link-local literal as that address, without brackets", () => {
    expect(allowProposal("[::1]", [])?.entry).toBe("::1")
    expect(allowProposal("::1", ["::1"])).toBeNull()
    expect(allowProposal("127.0.0.1", [])?.entry).toBe("127.0.0.1")
    expect(allowProposal("[fe80::1]", [])?.entry).toBe("fe80::1")
    expect(allowProposal("169.254.10.2", [])?.entry).toBe("169.254.10.2")
    // an IPv4-mapped entry is the IPv4 address, as the guard reads it
    expect(allowProposal("127.0.0.1", ["::ffff:127.0.0.1"])).toBeNull()
  })
  it("does not count a range or a name as reaching loopback", () => {
    expect(allowProposal("127.0.0.1", ["127.0.0.0/8", "localhost"])?.entry).toBe("127.0.0.1")
    expect(allowProposal("[::1]", ["::/0"])?.entry).toBe("::1")
    expect(allowProposal("169.254.10.2", ["169.254.0.0/16"])?.entry).toBe("169.254.10.2")
  })
  it("offers no entry for an unspecified or multicast address", () => {
    expect(allowProposal("0.0.0.0", [])).toMatchObject({ entry: null })
    expect(allowProposal("[::]", [])).toMatchObject({ entry: null })
    expect(allowProposal("224.0.0.1", [])).toMatchObject({ entry: null })
    expect(allowProposal("[ff02::1]", [])).toMatchObject({ entry: null })
  })
  it("treats an address inside a listed range as allowed", () => {
    expect(allowProposal("192.0.2.7", ["192.0.2.0/24"])).toBeNull()
    expect(allowProposal("192.0.2.7", ["192.0.2.7"])).toBeNull()
    expect(allowProposal("192.0.2.7", ["198.51.100.0/24"])?.entry).toBe("192.0.2.7")
    expect(allowProposal("[2001:db8::5]", ["2001:db8::/32"])).toBeNull()
    expect(allowProposal("[2001:db8:1::5]", ["2001:db8::/48"])?.entry).toBe("2001:db8:1::5")
    expect(allowProposal("192.0.2.7", ["2001:db8::/32"])?.entry).toBe("192.0.2.7")
  })
  it("never words a proposal as a certain refusal", () => {
    for (const h of ["api.example.net", "192.0.2.7", "localhost"]) expect(allowProposal(h, [])?.reason).not.toMatch(/refused/)
  })
})

describe("host key pin", () => {
  it("sends the fingerprint the user saw", async () => {
    const f = vi.fn(async () => new Response(JSON.stringify({ fingerprint: "SHA256:abc", repinned: false }), { status: 200 }))
    const r = await pinHostKey(f as unknown as typeof fetch, "host1", "SHA256:abc")
    expect(r.ok).toBe(true)
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/ai/targets/host1/pin")
    expect(init.method).toBe("POST")
    expect(JSON.parse(String(init.body))).toEqual({ fingerprint: "SHA256:abc" })
  })
  it("returns the 409 message as the changed-key state", async () => {
    const msg = "Host key changed since the test; test the connection again"
    const f = vi.fn(async () => new Response(JSON.stringify({ error: msg }), { status: 409 }))
    const r = await pinHostKey(f as unknown as typeof fetch, "host1", "SHA256:abc")
    expect(r).toEqual({ ok: false, status: 409, message: msg })
    expect(hostKeyChanged(r.ok ? "" : r.message)).toBe(true)
    expect(hostKeyChanged("The host key is not pinned yet")).toBe(false)
  })
})

describe("stored key and endpoint", () => {
  const base = { type: "openai-compatible", api: { endpoint: "https://llm.example.net/v1", model: "m" } }
  it("clears the key when the host changes, not when the path does", () => {
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://llm2.example.net/v1" }, true)).toBe(true)
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://llm.example.net/other" }, true)).toBe(false)
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://llm.example.net:8443/v1" }, true)).toBe(true)
  })
  it("does nothing without a stored key, and treats an empty endpoint as the provider's host", () => {
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://x.example.net" }, false)).toBe(false)
    const own = { type: "anthropic", api: { model: "m" } }
    expect(keyWillClear("anthropic", own, { ...formOf(own), api_endpoint: "https://proxy.example.net" }, true)).toBe(true)
    expect(keyWillClear("anthropic", own, { ...formOf(own), api_endpoint: "https://api.anthropic.com/v1" }, true)).toBe(false)
  })
  it("compares scheme and authority as the server does, with the port as typed", () => {
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "http://llm.example.net/v1" }, true)).toBe(true)
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://llm.example.net:443/v1" }, true)).toBe(true)
    const own = { type: "anthropic", api: { model: "m" } }
    expect(keyWillClear("anthropic", own, { ...formOf(own), api_endpoint: "https://api.anthropic.com:443" }, true)).toBe(true)
    const port = { type: "openai-compatible", api: { endpoint: "https://llm.example.net:443/v1", model: "m" } }
    expect(keyWillClear("openai-compatible", port, { ...formOf(port), api_endpoint: "https://llm.example.net/v1" }, true)).toBe(true)
  })
  it("keeps the key when only the case, the path or the user part changes", () => {
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "HTTPS://LLM.example.net/v2?x=1" }, true)).toBe(false)
    expect(keyWillClear("openai-compatible", base, { ...formOf(base), api_endpoint: "https://user@llm.example.net/v1" }, true)).toBe(false)
    expect(endpointKey("openai-compatible", formOf(base))).toBe("https://llm.example.net")
    expect(endpointKey("anthropic", formOf({ type: "anthropic" }))).toBe("https://api.anthropic.com")
    expect(endpointKey("openai-compatible", formOf({ api: { endpoint: "http://[2001:db8::1]:8080/v1" } }))).toBe("http://[2001:db8::1]:8080")
    expect(endpointKey("openai-compatible", formOf({ api: { endpoint: "llm.example.net/v1" } }))).toBe("llm.example.net/v1")
  })
  it("tells the user before save that the key will be cleared", () => {
    expect(keyHint(true, false, true)).toContain("saving clears the stored key. Enter the key again")
    expect(keyHint(true, true, true)).toContain("stores the one you typed")
    expect(keyHint(false, false, true)).toContain("Leave empty to keep it")
    expect(keyHint(false, false, false)).toBeUndefined()
  })
  it("makes an enabled keyed target ask for the key again once the key is cleared", () => {
    const f = { ...formOf({ type: "anthropic", enabled: true, daily_cap_usd: 5, api: { model: "m" } }) }
    expect(checkTarget("anthropic", f, { hasKey: false, typedKey: false, pinned: true })?.field).toBe("api_key")
  })
})

describe("tools select", () => {
  it("asks for read-write and sets nothing until confirmed", () => {
    const set = vi.fn()
    const ask = vi.fn()
    applyToolsChoice("read", "read-write", set, ask)
    expect(ask).toHaveBeenCalledOnce()
    expect(set).not.toHaveBeenCalled()
  })
  it("sets any other choice at once", () => {
    const set = vi.fn()
    const ask = vi.fn()
    applyToolsChoice("read-write", "read", set, ask)
    applyToolsChoice("read", "off", set, ask)
    expect(set.mock.calls).toEqual([["read"], ["off"]])
    expect(ask).not.toHaveBeenCalled()
  })
})

describe("reordering", () => {
  it("moves the focus to the other arrow when one reaches an end", () => {
    expect(reorderFocus(-1, 0, 3)).toBe("down")
    expect(reorderFocus(1, 2, 3)).toBe("up")
    expect(reorderFocus(-1, 1, 3)).toBeNull()
    expect(reorderFocus(1, 0, 1)).toBeNull()
  })
  it("announces the new position", () => {
    expect(movedText("cloud1", 0, 3)).toBe("cloud1 moved to position 1 of 3")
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
  it("says nothing for a stored value, which both names carry alike", () => {
    expect(aliasNotes({ "triage.min_interval": val("db", "10m"), "ai.tasks.triage.min_interval": val("db", "10m") })).toEqual({})
  })
})

describe("host names network.allow accepts", () => {
  it("proposes no entry for a name the allowlist cannot hold", () => {
    expect(allowProposal("a_b.example.net", [])).toMatchObject({ entry: null })
    expect(allowProposal("bücher.example", [])).toMatchObject({ entry: null })
    expect(allowProposal("-x.example.net", [])).toMatchObject({ entry: null })
    expect(allowProposal("a_b.example.net", [])?.reason).toMatch(/letters, digits and hyphens/)
    expect(allowProposal("api-2.example.net", [])?.entry).toBe("api-2.example.net")
  })
  it("takes the host name as typed, not converted", () => {
    expect(hostOf("openai-compatible", formOf({ api: { endpoint: "https://bücher.example/v1" } }))).toBe("bücher.example")
    expect(hostOf("webhook", formOf({ type: "webhook", webhook: { url: "https://user@Hook.example.net:8443/x" } }))).toBe("hook.example.net")
    expect(hostOf("openai-compatible", formOf({ api: { endpoint: "http://[2001:db8::1]:8080/v1" } }))).toBe("[2001:db8::1]")
  })
})

describe("saveTarget", () => {
  type Call = [string, RequestInit]
  const fake = (fail: (url: string, method: string) => boolean) =>
    vi.fn(async (url: string, init: RequestInit) => (fail(url, String(init.method)) ? new Response(JSON.stringify({ error: "no" }), { status: 400 }) : new Response(JSON.stringify({ changed: [], keyCleared: false }), { status: 200 })))
  const steps = (f: ReturnType<typeof fake>) => (f.mock.calls as unknown as Call[]).map(([u, i]) => `${i.method} ${u}`)
  const row = { type: "webhook", enabled: true, webhook: { url: "https://hook.example.net/x" } }
  const secret = "/api/config/secrets/" + encodeURIComponent("list:ai.targets/hook1/webhook.secret_env")
  it("stores a new secret before the row and deletes it when the row fails", async () => {
    const f = fake((u) => u.startsWith("/api/ai/"))
    const r = await saveTarget(f as unknown as typeof fetch, { type: "webhook", id: "hook1", row, typed: "s3cret", oldRef: "" })
    expect(r).toMatchObject({ ok: false, message: "no" })
    expect(steps(f)).toEqual([`PUT ${secret}`, "PUT /api/ai/targets/hook1", `DELETE ${secret}`])
  })
  it("deletes the new secret when the old reference was a variable name", async () => {
    const f = fake((u) => u.startsWith("/api/ai/"))
    await saveTarget(f as unknown as typeof fetch, { type: "webhook", id: "hook1", row, typed: "s3cret", oldRef: "PANOPTICON_INT_HOOK" })
    expect(steps(f)).toEqual([`PUT ${secret}`, "PUT /api/ai/targets/hook1", `DELETE ${secret}`])
  })
  it("leaves a stored secret alone when the row fails", async () => {
    const f = fake((u) => u.startsWith("/api/ai/"))
    const r = await saveTarget(f as unknown as typeof fetch, { type: "webhook", id: "hook1", row, typed: "s3cret", oldRef: "secret:list:ai.targets/hook1/webhook.secret_env" })
    expect(r.ok).toBe(false)
    expect(steps(f)).toEqual(["PUT /api/ai/targets/hook1"])
  })
  it("replaces a stored secret after the row is saved, and says so when that fails", async () => {
    const f = fake((u) => u.startsWith("/api/config/"))
    const r = await saveTarget(f as unknown as typeof fetch, { type: "webhook", id: "hook1", row, typed: "s3cret", oldRef: "secret:list:ai.targets/hook1/webhook.secret_env" })
    expect(steps(f)).toEqual(["PUT /api/ai/targets/hook1", `PUT ${secret}`])
    expect(r).toMatchObject({ ok: true, secretError: "no" })
    const body = JSON.parse(String((f.mock.calls[0] as unknown as Call)[1].body))
    expect(body.webhook.secret_env).toBe("secret:list:ai.targets/hook1/webhook.secret_env")
  })
  it("sends an API key with the row", async () => {
    const f = fake(() => false)
    const r = await saveTarget(f as unknown as typeof fetch, { type: "openai", id: "cloud1", row: { type: "openai" }, typed: "k", oldRef: "" })
    expect(r).toMatchObject({ ok: true, keyCleared: false })
    expect(JSON.parse(String((f.mock.calls[0] as unknown as Call)[1].body))).toEqual({ type: "openai", apiKey: "k" })
  })
})
