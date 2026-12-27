import { describe, expect, it, vi } from "vitest"
import { checkRow, hiddenLine, LIST_SPECS, rowOf, rowSecretName, saveList, valuesOf, withSaved } from "@/lib/lists"

const checks = LIST_SPECS["probes.checks"]
const senders = LIST_SPECS["ingest.senders"]
const resp = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }))

describe("list rows", () => {
  it("builds the id of a check from node and id", () => {
    expect(checks.idOf({ node: "host1", id: "ssh" })).toBe("host1/ssh")
    expect(checks.idOf({ node: "host1", id: "" })).toBe("")
  })
  it("turns a stored row into a form and back without losing unknown fields", () => {
    const base = { node: "host1", id: "ssh", type: "tls", target: "192.0.2.10:22", interval: "1m0s", insecure: true, future_field: 7 }
    const v = valuesOf(checks, base)
    expect(v.interval).toBe("1m")
    expect(v.insecure).toBe(true)
    const row = rowOf(checks, base, { ...v, target: "192.0.2.11:22", keyword: "" })
    expect(row).toMatchObject({ node: "host1", id: "ssh", type: "tls", target: "192.0.2.11:22", interval: "1m", insecure: true, future_field: 7 })
    expect("keyword" in row).toBe(false)
  })
  it("sends numbers as numbers, lists as lists and the tri-state as a boolean when chosen", () => {
    const v = { ...valuesOf(checks, {}), node: "host1", id: "web", type: "http", target: "https://host1.example.net", expect_status: "204", affects_node: "no" }
    expect(rowOf(checks, {}, v)).toMatchObject({ expect_status: 204, affects_node: false })
    expect(rowOf(checks, {}, { ...v, affects_node: "" })).not.toHaveProperty("affects_node")
    expect(rowOf(LIST_SPECS["probes.groups"], {}, { node: "host1", min_down: "2", members: "a, b\nc" })).toEqual({ node: "host1", min_down: 2, members: ["a", "b", "c"] })
  })
  it("checks required fields, numbers, durations and references", () => {
    expect(checkRow(checks, valuesOf(checks, {}))).toEqual({ field: "node", message: "is required" })
    const ok = { ...valuesOf(checks, {}), node: "host1", id: "ssh", type: "tcp", target: "h:22" }
    expect(checkRow(checks, ok)).toBeNull()
    expect(checkRow(checks, { ...ok, interval: "soon" })?.field).toBe("interval")
    expect(checkRow(checks, { ...ok, down_after: "x" })?.field).toBe("down_after")
    expect(checkRow(senders, { name: "host1", token_env: "sk-abc123" })?.field).toBe("token_env")
    expect(checkRow(senders, { name: "host1", token_env: "secret:list:ingest.senders/host1/token_env" })).toBeNull()
    expect(checkRow(senders, { name: "host1", token_env: "" })).toBeNull()
  })
  it("refuses the placeholder of a withheld value", () => {
    const bad = checkRow(checks, { ...valuesOf(checks, {}), node: "host1", id: "web", type: "http", target: "(withheld)" })
    expect(bad?.field).toBe("target")
    expect(bad?.message).toContain("enter this value again")
  })
  it("names the stored secret of a row field", () => {
    expect(rowSecretName("ingest.senders", "host1", "token_env")).toBe("list:ingest.senders/host1/token_env")
  })
  it("words a hidden row", () => {
    expect(hiddenLine("host1")).toBe("host1 is hidden by the row of the same id set in the environment")
  })
})

describe("saveList", () => {
  it("sends the whole set of the list in one PUT", async () => {
    const f = vi.fn(() => resp(200, { changed: ["ingest.senders[host2]"] }))
    const r = await saveList(f as unknown as typeof fetch, "general", "ingest.senders", [{ name: "host2" }, { name: "host3" }])
    expect(f).toHaveBeenCalledTimes(1)
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/config/general")
    expect(init.method).toBe("PUT")
    expect(JSON.parse(init.body as string)).toEqual({ list: "ingest.senders", rows: [{ name: "host2" }, { name: "host3" }] })
    expect(r).toEqual({ kind: "saved", changed: ["ingest.senders[host2]"] })
  })
  it("reports a 409 with the rows and a 400 with the loader message", async () => {
    expect(await saveList((() => resp(409, { error: "env rows", keys: ["ingest.senders[host1]"] })) as unknown as typeof fetch, "general", "ingest.senders", [])).toEqual({ kind: "conflict", message: "env rows", keys: ["ingest.senders[host1]"] })
    expect(await saveList((() => resp(400, { error: "ingest.senders[host2]: token_env: must be a reference" })) as unknown as typeof fetch, "general", "ingest.senders", [])).toEqual({ kind: "invalid", message: "ingest.senders[host2]: token_env: must be a reference" })
  })
})

describe("withSaved", () => {
  it("keeps the mark of a saved list through the editor being mounted again, and clears it on request", () => {
    let saved = withSaved([], "ingest.senders", true)
    expect(saved).toEqual(["ingest.senders"])
    // the editor unmounts and mounts again with the reloaded rows: the page's marks are untouched
    expect(withSaved(saved, "probes.checks", true)).toEqual(["ingest.senders", "probes.checks"])
    saved = withSaved(saved, "ingest.senders", true)
    expect(saved).toEqual(["ingest.senders"])
    expect(withSaved(saved, "ingest.senders", false)).toEqual([])
  })
})

describe("the check fields by type", () => {
  const field = (name: string) => checks.fields.find((f) => f.name === name)!
  it("offers dns and the new fields", () => {
    expect(field("type").options).toEqual(["tcp", "http", "tls", "dns"])
    expect(field("record")).toMatchObject({ label: "Record type", kind: "enum", options: ["A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "PTR"], onlyFor: ["dns"] })
    expect(field("resolver")).toMatchObject({ label: "Resolver", kind: "text", onlyFor: ["dns"] })
    expect(field("expect")).toMatchObject({ label: "Expected answers", kind: "strings", onlyFor: ["dns"] })
    expect(field("json_path")).toMatchObject({ label: "JSON path", kind: "text", onlyFor: ["http"] })
    expect(field("json_expect")).toMatchObject({ label: "Expected JSON value", kind: "text", onlyFor: ["http"] })
    expect(field("expect_status").onlyFor).toEqual(["http"])
    expect(field("keyword").onlyFor).toEqual(["http"])
    expect(field("expect_failure")).toMatchObject({ label: "Healthy only while it does not answer", kind: "bool" })
    expect(field("expect_failure").onlyFor).toBeUndefined()
  })
  it("takes one expected answer per line, commas included", () => {
    expect(field("expect")).toMatchObject({ lines: true, hint: "One per line" })
    expect(field("record").hint).toBe("Default A")
    const v = { ...valuesOf(checks, {}), node: "host1", id: "txt", type: "dns", target: "example.org", record: "TXT", expect: "a=1, b=2\n\n c=3 \n" }
    const row = rowOf(checks, {}, v)
    expect(row.expect).toEqual(["a=1, b=2", "c=3"])
    const form = valuesOf(checks, row)
    expect(form.expect).toBe("a=1, b=2\nc=3")
    expect(rowOf(checks, row, { ...form, expect: `${form.expect}\nd=4` }).expect).toEqual(["a=1, b=2", "c=3", "d=4"])
  })
  it("offers the certificate skip for http and tls only", () => {
    expect(field("insecure").onlyFor).toEqual(["http", "tls"])
    const v = { ...valuesOf(checks, {}), node: "host1", id: "ssh", type: "tcp", target: "h:22", insecure: true }
    expect(rowOf(checks, {}, v)).not.toHaveProperty("insecure")
  })
  it("never sends a field the type does not take", () => {
    const base = { node: "host1", id: "web", type: "http", target: "https://files.example.org/", keyword: "ok", expect_status: 200, json_path: "a.b", json_expect: "1" }
    const row = rowOf(checks, base, { ...valuesOf(checks, base), type: "dns", target: "example.org", record: "MX", resolver: "192.0.2.53", expect: "mail.example.org" })
    expect(row).toEqual({ node: "host1", id: "web", type: "dns", target: "example.org", record: "MX", resolver: "192.0.2.53", expect: ["mail.example.org"] })
    const back = rowOf(checks, row, { ...valuesOf(checks, row), type: "tcp", target: "host1.example.org:22" })
    expect(back).toEqual({ node: "host1", id: "web", type: "tcp", target: "host1.example.org:22" })
  })
  it("leaves empty new fields out of the row", () => {
    const v = { ...valuesOf(checks, {}), node: "host1", id: "ns", type: "dns", target: "example.org" }
    expect(rowOf(checks, {}, v)).toEqual({ node: "host1", id: "ns", type: "dns", target: "example.org" })
  })
  it("does not check a hidden field", () => {
    const v = { ...valuesOf(checks, {}), node: "host1", id: "ssh", type: "tcp", target: "h:22", expect_status: "x" }
    expect(checkRow(checks, v)).toBeNull()
  })
  it("keeps stored expected answers that hold a comma while they are not edited", () => {
    const base = { node: "host1", id: "txt", type: "dns", target: "example.org", record: "TXT", expect: ["a=1, b=2"] }
    expect(rowOf(checks, base, { ...valuesOf(checks, base), interval: "5m" }).expect).toEqual(["a=1, b=2"])
  })
})
