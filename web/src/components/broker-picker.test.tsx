import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { BrokerPickerView } from "@/components/broker-picker"
import { BrokerNotice } from "@/integrations"
import { formOf, rowOf } from "@/lib/ai"
import type { BrokersAnswer } from "@/lib/brokers"

const answer: BrokersAnswer = { default: "main", brokers: [{ id: "main", name: "Main broker", enabled: true, default: true, broker: "tcp://host1:1883", agents: true, baseTopic: "server-status", connected: true }] }
const props = { id: "pick", onChange: () => {} }

describe("BrokerPickerView", () => {
  it("shows an empty choice as the default broker", () => {
    const html = renderToStaticMarkup(<BrokerPickerView {...props} value="" answer={answer} />)
    expect(html).toContain("Default broker (Main broker)")
    expect(html).not.toContain("missing")
  })
  it("shows a known broker by name", () => {
    expect(renderToStaticMarkup(<BrokerPickerView {...props} value="main" answer={answer} />)).toContain("Main broker")
  })
  it("shows a choice no broker has as missing, with a message, not as the default", () => {
    const html = renderToStaticMarkup(<BrokerPickerView {...props} value="gone" answer={answer} />)
    expect(html).toContain("gone (missing)")
    expect(html).toContain("No MQTT broker has the id gone")
    expect(html).toContain('aria-invalid="true"')
    expect(html).not.toContain("Default broker (Main broker)")
  })
})

describe("BrokerNotice", () => {
  it("is empty without a notice or old keys", () => {
    expect(renderToStaticMarkup(<BrokerNotice answer={answer} />)).toBe("")
    expect(renderToStaticMarkup(<BrokerNotice answer={null} />)).toBe("")
  })
  it("shows the server's notice and what to delete", () => {
    const html = renderToStaticMarkup(<BrokerNotice answer={{ ...answer, notice: "Set PANOPTICON_SECRETS_KEY and restart.", legacyKeys: [{ key: "mqtt.broker", source: "file" }] }} />)
    expect(html).toContain("Set PANOPTICON_SECRETS_KEY and restart.")
    expect(html).toContain("Delete the mqtt: block from the config file (mqtt.broker).")
  })
})

describe("MQTT target broker", () => {
  it("reads and writes mqtt.broker, left out when empty", () => {
    const f = formOf({ type: "mqtt", mqtt: { prefix: "triage", broker: "edge" } })
    expect(f.mqtt_broker).toBe("edge")
    expect(rowOf("mqtt", {}, f).mqtt).toEqual({ prefix: "triage", broker: "edge" })
    expect(rowOf("mqtt", {}, { ...f, mqtt_broker: "" }).mqtt).toEqual({ prefix: "triage" })
  })
})
