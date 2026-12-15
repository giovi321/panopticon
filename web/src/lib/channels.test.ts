import { describe, expect, it } from "vitest"
import { channelHref, health, lastSent, readTest, routeChanges, selectedFromHash, settingRows, takes, type Channel, type ChannelOutbox, type RoutedRule } from "./channels"

const ch = (over: Partial<Channel> = {}): Channel => ({
  id: "telegram",
  type: "telegram",
  enabled: true,
  events: ["raised", "worse"],
  trackedOnly: false,
  settings: {},
  ...over,
})

const ob = (over: Partial<ChannelOutbox> = {}): ChannelOutbox => ({
  channel: "telegram",
  counts: { pending: 0, sent: 0, failed: 0 },
  deliveries: [],
  ...over,
})

const d = (status: "pending" | "sent" | "failed", extra: object = {}) => ({
  id: 1,
  source: "issue" as const,
  title: "t",
  kind: "raised",
  status,
  attempts: 1,
  created: "2026-12-07T10:00:00Z",
  ...extra,
})

describe("takes", () => {
  it("reads all and an empty list as every event", () => {
    expect(takes(ch({ events: ["all"] }))).toEqual({ every: true, kinds: [] })
    expect(takes(ch({ events: [] }))).toEqual({ every: true, kinds: [] })
    expect(takes(ch())).toEqual({ every: false, kinds: ["raised", "worse"] })
  })
})

describe("routeChanges", () => {
  it("lists kinds a rule adds to or takes from the channel", () => {
    const rules: RoutedRule[] = [
      { id: 1, name: "Disk", enabled: true, routes: { recovered: ["telegram"], raised: ["mqtt"], worse: ["telegram", "mqtt"] } },
      { id: 2, name: "Ping", enabled: false, routes: null },
      { id: 3, name: "Agent", enabled: true, routes: { agent_note: ["mqtt"] } },
    ]
    expect(routeChanges(ch(), rules)).toEqual([{ id: 1, name: "Disk", enabled: true, adds: ["recovered"], removes: ["raised"] }])
  })

  it("on a channel that takes everything, a rule only takes kinds away", () => {
    const rules = [{ id: 3, name: "Agent", enabled: true, routes: { agent_note: ["telegram"], raised: ["mqtt", "vault"] } }]
    expect(routeChanges(ch({ id: "vault", events: ["all"] }), rules)).toEqual([
      { id: 3, name: "Agent", enabled: true, adds: [], removes: ["agent_note"] },
    ])
  })
})

describe("health", () => {
  it("is off for a switched-off channel, whatever its outbox", () => {
    expect(health(ch({ enabled: false }), ob({ counts: { pending: 3, sent: 0, failed: 1 } }))).toEqual({ word: "off", tone: "off" })
  })
  it("names an unavailable vault", () => {
    expect(health(ch({ type: "vault", status: "unavailable" }), null).tone).toBe("ochre")
  })
  it("is retrying when a pending delivery has failed attempts", () => {
    const o = ob({ counts: { pending: 1, sent: 2, failed: 0 }, deliveries: [d("pending", { attempts: 3, lastError: "503" }), d("sent")] })
    expect(health(ch(), o)).toEqual({ word: "retrying", tone: "ochre" })
  })
  it("is blaze when the newest finished delivery failed", () => {
    const o = ob({ counts: { pending: 1, sent: 1, failed: 1 }, deliveries: [d("pending", { attempts: 0 }), d("failed"), d("sent")] })
    expect(health(ch(), o)).toEqual({ word: "last send failed", tone: "blaze" })
  })
  it("counts queued messages without an error, and is quiet when healthy", () => {
    expect(health(ch(), ob({ counts: { pending: 2, sent: 5, failed: 0 }, deliveries: [d("pending", { attempts: 0 }), d("sent")] }))).toEqual({
      word: "2 queued",
      tone: "quiet",
    })
    expect(health(ch(), ob({ counts: { pending: 0, sent: 5, failed: 1 }, deliveries: [d("sent"), d("failed")] }))).toEqual({ word: "", tone: "quiet" })
  })
})

describe("lastSent", () => {
  it("is the done time of the newest sent message", () => {
    expect(lastSent(ob({ deliveries: [d("pending"), d("sent", { done: "2026-12-07T10:00:30Z" })] }))).toBe("2026-12-07T10:00:30Z")
    expect(lastSent(ob())).toBeUndefined()
    expect(lastSent(null)).toBeUndefined()
  })
})

describe("settingRows", () => {
  it("sorts keys and shows non-strings as JSON", () => {
    expect(settingRows({ url: "https://x", chat_id: "-1", n: 5 })).toEqual([
      ["chat_id", "-1"],
      ["n", "5"],
      ["url", "https://x"],
    ])
  })
})

describe("readTest", () => {
  const at = "2026-12-07T10:00:00Z"
  it("reads a 200 as delivered", () => {
    expect(readTest(200, { ok: true }, at)).toEqual({ phase: "delivered", at })
  })
  it("shows the channel's own error on a 502", () => {
    expect(readTest(502, { ok: false, error: "webhook: 503 Service Unavailable" }, at)).toEqual({
      phase: "failed",
      at,
      error: "webhook: 503 Service Unavailable",
    })
  })
  it("names the session, a missing channel and other answers", () => {
    expect(readTest(401, null, at)).toMatchObject({ error: expect.stringContaining("session has ended") })
    expect(readTest(404, { error: "not found" }, at)).toMatchObject({ error: "This channel no longer exists. Reload the page" })
    expect(readTest(500, null, at)).toMatchObject({ error: "The server answered 500" })
  })
})

describe("channelHref", () => {
  it("round-trips through selectedFromHash", () => {
    expect(selectedFromHash(channelHref("a/b"))).toBe("a/b")
  })
})

describe("selectedFromHash", () => {
  it("reads the channel id", () => {
    expect(selectedFromHash("#/settings/channels/n8n")).toBe("n8n")
    expect(selectedFromHash("#/settings/channels/a%2Fb/")).toBe("a/b")
    expect(selectedFromHash("#/settings/channels")).toBeNull()
    expect(selectedFromHash("#/channels/n8n")).toBeNull()
    expect(selectedFromHash("#/rules")).toBeNull()
  })
})
