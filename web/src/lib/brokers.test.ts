import { describe, expect, it } from "vitest"
import { BROKER_WIDGET, brokerNotices, brokerOptions, brokerStatus, choiceText, defaultBroker, defaultLabel, hostnameOf, isMissing, lastMessageText, legacyLines, refusedByAllowlist, type BrokersAnswer, type BrokerView } from "@/lib/brokers"

const b = (over: Partial<BrokerView>): BrokerView => ({ id: "mqtt", name: "MQTT broker", enabled: true, default: false, broker: "tcp://host1:1883", agents: true, baseTopic: "server-status", connected: true, ...over })
const two: BrokersAnswer = { default: "main", brokers: [b({ id: "main", name: "Main broker", default: true }), b({ id: "edge", name: "Edge", broker: "ssl://host2.example.net:8883", enabled: false })] }

describe("default broker", () => {
  it("names the default broker in the first option", () => {
    expect(defaultLabel(two)).toBe("Default broker (Main broker)")
    expect(defaultBroker(two)?.id).toBe("main")
  })
  it("falls back to the broker flagged default when the id is empty", () => {
    expect(defaultBroker({ default: "", brokers: two.brokers })?.id).toBe("main")
  })
  it("says so when no broker is set up, or the list has not loaded", () => {
    expect(defaultLabel({ default: "", brokers: [] })).toBe("Default broker (none set up)")
    expect(defaultLabel(null)).toBe("Default broker (none set up)")
  })
})

describe("brokerOptions", () => {
  it("lists the default first, then each broker by name with its id", () => {
    const o = brokerOptions(two, "")
    expect(o.map((x) => x.value)).toEqual(["", "main", "edge"])
    expect(o[0].label).toBe("Default broker (Main broker)")
    expect(o[1]).toMatchObject({ label: "Main broker", meta: "main", note: "Default broker" })
    expect(o[2]).toMatchObject({ label: "Edge", meta: "edge", note: "Switched off" })
  })
  it("keeps a chosen id that no broker has, marked missing", () => {
    const o = brokerOptions(two, "gone")
    expect(o[o.length - 1]).toMatchObject({ value: "gone", label: "gone (missing)" })
    expect(isMissing("gone", two)).toBe(true)
  })
  it("does not add a missing entry for the default, a known id or an unloaded list", () => {
    expect(brokerOptions(two, "")).toHaveLength(3)
    expect(brokerOptions(two, "edge")).toHaveLength(3)
    expect(isMissing("gone", null)).toBe(false)
    expect(isMissing("", two)).toBe(false)
  })
})

describe("choiceText", () => {
  it("shows an empty choice as the default, a known one by name, an unknown one as missing", () => {
    expect(choiceText("", two)).toEqual({ text: "Default broker (Main broker)", missing: false })
    expect(choiceText("edge", two)).toEqual({ text: "Edge (edge)", missing: false })
    expect(choiceText("gone", two)).toEqual({ text: "gone (missing)", missing: true })
  })
})

describe("health words", () => {
  const now = Date.parse("2026-12-13T10:10:00Z")
  it("formats the last message", () => {
    expect(lastMessageText(undefined, now)).toBe("no message yet")
    expect(lastMessageText("2026-12-13T10:09:50Z", now)).toBe("last message now")
    expect(lastMessageText("2026-12-13T10:05:00Z", now)).toBe("last message 5 min ago")
  })
  it("is quiet when connected, blaze with the error when not, off when switched off", () => {
    expect(brokerStatus(b({ lastMessageAt: "2026-12-13T10:05:00Z" }), now)).toEqual({ tone: "quiet", text: "connected, last message 5 min ago" })
    expect(brokerStatus(b({ connected: false, lastError: "bad user name or password" }), now)).toEqual({ tone: "blaze", text: "not connected: bad user name or password" })
    expect(brokerStatus(b({ connected: false }), now).text).toBe("not connected")
    expect(brokerStatus(b({ enabled: false, connected: false }), now)).toEqual({ tone: "off", text: "switched off" })
  })
})

describe("notices", () => {
  it("says what to delete per place", () => {
    expect(
      legacyLines([
        { key: "mqtt.broker", source: "file" },
        { key: "mqtt.username", source: "file" },
        { key: "mqtt.client_id", source: "env" },
        { key: "mqtt.server_status.base_topic", source: "db" },
      ]),
    ).toEqual(["Delete the mqtt: block from the config file (mqtt.broker, mqtt.username).", "Remove the environment variables for mqtt.client_id.", "Clear the stored values of mqtt.server_status.base_topic."])
    expect(legacyLines(undefined)).toEqual([])
  })
  it("is empty when there is nothing to say", () => {
    expect(brokerNotices({ default: "", brokers: [] })).toEqual({ notice: "", legacy: [] })
    expect(brokerNotices(null)).toEqual({ notice: "", legacy: [] })
    expect(brokerNotices({ default: "", brokers: [], notice: " Set PANOPTICON_SECRETS_KEY. " }).notice).toBe("Set PANOPTICON_SECRETS_KEY.")
  })
})

describe("test refusal", () => {
  it("reads the host of a broker address", () => {
    expect(hostnameOf("tcp://host1:1883")).toBe("host1")
    expect(hostnameOf("ssl://user@host2.example.net:8883/x")).toBe("host2.example.net")
    expect(hostnameOf("tcp://[2001:db8::1]:1883")).toBe("[2001:db8::1]")
    expect(hostnameOf("host1:1883")).toBe("")
  })
  it("recognises an answer that names network.allow", () => {
    expect(refusedByAllowlist("host1 is not in network.allow")).toBe(true)
    expect(refusedByAllowlist("bad user name or password")).toBe(false)
  })
  it("uses one widget name", () => {
    expect(BROKER_WIDGET).toBe("mqtt-broker")
  })
})
