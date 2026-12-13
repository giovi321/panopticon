import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { enterSaves, SecretRow, SettingRow } from "@/components/setting-row"
import type { ConfigSecret, ConfigValue, SchemaKey } from "@/lib/config"

const retention: SchemaKey = {
  path: "storage.retention.resolved_days",
  section: "data",
  label: "Keep resolved issues for (days)",
  type: "int",
  class: "hot",
  secret: false,
  envName: "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS",
  min: 0,
  default: 400,
}

const restartKey: SchemaKey = { path: "probes.concurrency", section: "probes", label: "Concurrent probes", type: "int", class: "restart", secret: false, envName: "PANOPTICON_PROBES_CONCURRENCY", min: 1, default: 16 }

const val = (over: Partial<ConfigValue>): ConfigValue => ({ value: 400, source: "default", restartPending: false, overridden: false, ...over })
const noop = () => {}

describe("SettingRow", () => {
  it("shows a file value without a control and with the exact line", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({ source: "file", filePath: "storage.retention.resolved_days" })} onChange={noop} />)
    expect(html).not.toContain("<input")
    expect(html).not.toContain("<select")
    expect(html).not.toContain('role="switch"')
    expect(html).toContain("Set in the config file (storage.retention.resolved_days). Change it there")
    expect(html).toContain("file: storage.retention.resolved_days")
    expect(html).toContain("400")
  })

  it("shows an environment value without a control and with the exact line", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({ source: "env", envName: "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS" })} onChange={noop} />)
    expect(html).not.toContain("<input")
    expect(html).toContain("Set in the environment (PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS). Change it there")
    expect(html).toContain("env: PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS")
  })

  it("shows the date and the user of a stored value, with a control", () => {
    const at = new Date(2026, 11, 11, 14, 2).toISOString()
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({ source: "db", updatedAt: at, updatedBy: "admin" })} onChange={noop} />)
    expect(html).toContain("stored, 11 Dec 14:02 by admin")
    expect(html).toContain("<input")
  })

  it("names the default source and keeps the control", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({})} onChange={noop} />)
    expect(html).toContain(">default<")
    expect(html).toContain("<input")
  })

  it("shows the Restart needed lozenge when a restart is pending", () => {
    const html = renderToStaticMarkup(<SettingRow k={restartKey} r={val({ value: 8, source: "db", restartPending: true, updatedBy: "u" })} onChange={noop} />)
    expect(html).toContain("Restart needed")
    expect(renderToStaticMarkup(<SettingRow k={restartKey} r={val({ value: 16 })} onChange={noop} />)).not.toContain("Restart needed")
  })

  it("shows a bootstrap key read only when neither the file nor the environment sets it", () => {
    const boot: SchemaKey = { path: "listen", section: "general", label: "Listen address", type: "string", class: "bootstrap", secret: false, default: "127.0.0.1:8080" }
    const html = renderToStaticMarkup(<SettingRow k={boot} r={val({ value: "127.0.0.1:8080" })} onChange={noop} />)
    expect(html).not.toContain("<input")
    expect(html).toContain("Set this in the config file or the environment")
  })

  it("says a stored value is overridden by the file and offers to clear it", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({ source: "file", filePath: "storage.retention.resolved_days", overridden: true })} onChange={noop} onClear={noop} />)
    expect(html).toContain("overridden by the file")
    expect(html).toContain("Clear stored value")
  })

  it("puts an error under the field it names", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({})} onChange={noop} error="must be at least 0" />)
    expect(html).toContain("must be at least 0")
    expect(html).toContain('aria-invalid="true"')
  })

  it("stacks label, control and source in that order", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({ source: "db", updatedAt: "2026-12-11T14:02:00Z", updatedBy: "u" })} onChange={noop} />)
    const a = html.indexOf("Keep resolved issues for")
    const b = html.indexOf("<input")
    const c = html.indexOf("stored, ")
    expect(a).toBeGreaterThan(-1)
    expect(b).toBeGreaterThan(a)
    expect(c).toBeGreaterThan(b)
  })

  it("names the control with its label", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={val({})} onChange={noop} />)
    const id = /<input[^>]* id="([^"]+)"/.exec(html)?.[1]
    expect(id).toBeTruthy()
    expect(html).toContain(`<label for="${id}"`)
  })

  it("shows a stored duration as a number and a unit", () => {
    const k: SchemaKey = { path: "maintenance.switch_for", section: "maintenance", label: "Maintenance switch duration", type: "duration", class: "hot", secret: false, default: "2h" }
    const html = renderToStaticMarkup(<SettingRow k={k} r={val({ value: "2h0m0s", source: "db", updatedBy: "admin" })} onChange={noop} />)
    expect(html).toContain('value="2"')
    expect(html).toMatch(/<option value="h" selected="">hours<\/option>/)
    expect(html).not.toContain("0m0s")
  })

  it("shows a duration in trail units when read only", () => {
    const k: SchemaKey = { path: "stale_after", section: "general", label: "Stale after", type: "duration", class: "restart", secret: false, default: "5m" }
    const html = renderToStaticMarkup(<SettingRow k={k} r={val({ value: "5m30s", source: "file", filePath: "stale_after" })} onChange={noop} />)
    expect(html).toContain("5 min 30 s")
  })
})

const apiKey: SchemaKey = { path: "triage.claudeapi.api_key_env", section: "ai-targets", label: "Claude API key", type: "secret", class: "hot", secret: true, envName: "ANTHROPIC_API_KEY" }
const sec = (over: Partial<ConfigSecret>): ConfigSecret => ({ set: false, source: "default", unreadable: false, restartPending: false, ...over })

describe("SecretRow", () => {
  it("never shows a value and offers a write-only field", () => {
    const html = renderToStaticMarkup(<SecretRow k={apiKey} s={sec({ set: true, source: "db", updatedAt: "2026-12-11T14:02:00Z", updatedBy: "admin" })} available reason="" onSave={noop} onClear={noop} />)
    expect(html).toContain("Set")
    expect(html).toContain('type="password"')
    expect(html).not.toMatch(/value="[^"]+"/)
    expect(html).toContain("by admin")
  })

  it("explains an unset secrets key with the exact text and offers no field", () => {
    const html = renderToStaticMarkup(<SecretRow k={apiKey} s={sec({})} available={false} reason="unset" onSave={noop} onClear={noop} />)
    expect(html).toContain("Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here")
    expect(html).not.toContain("<input")
  })

  it("says a secret stored with another key must be entered again", () => {
    const html = renderToStaticMarkup(<SecretRow k={apiKey} s={sec({ source: "db", unreadable: true })} available reason="" onSave={noop} onClear={noop} />)
    expect(html).toContain("Stored with a key this Panopticon no longer has. Enter it again")
    expect(html).not.toContain("decrypt")
  })

  it("shows an environment secret without a control", () => {
    const html = renderToStaticMarkup(<SecretRow k={apiKey} s={sec({ set: true, source: "env", envName: "ANTHROPIC_API_KEY" })} available reason="" onSave={noop} onClear={noop} />)
    expect(html).not.toContain("<input")
    expect(html).toContain('Taken from the environment (<span class="font-mono">ANTHROPIC_API_KEY</span>). The environment wins over a value stored here')
  })
  it("offers no entry field for a secret that only the file or the environment sets", () => {
    const key: SchemaKey = { path: "auth.session_key_env", section: "general", label: "Session key", type: "secret", class: "bootstrap", secret: true }
    const html = renderToStaticMarkup(<SecretRow k={key} s={{ set: false, source: "default", unreadable: false, restartPending: false }} available reason="" onSave={noop} onClear={noop} />)
    expect(html).toContain("Set in the config file or the environment only")
    expect(html).not.toContain('type="password"')
  })
})

describe("SecretRow structure", () => {
  const key: SchemaKey = { path: "mqtt.password", section: "general", label: "Broker password", type: "string", class: "hot", secret: true }
  const stored: ConfigSecret = { set: true, source: "db", updatedAt: "2026-12-11T14:02:00Z", updatedBy: "admin", unreadable: false, restartPending: false }
  const row = (over: Record<string, unknown> = {}) => renderToStaticMarkup(<SecretRow k={key} s={stored} available reason="" onSave={noop} onClear={noop} {...over} />)

  it("is a group, not a form, and its buttons do not submit", () => {
    const html = row()
    expect(html).not.toContain("<form")
    expect(html).toContain('role="group" aria-label="Broker password"')
    expect(html).not.toContain('type="submit"')
    expect(html).toContain('type="button"')
  })
  it("saves on Enter and stops the key there", () => {
    expect(enterSaves("Enter")).toBe(true)
    expect(enterSaves("a")).toBe(false)
  })
  it("keeps the visible label as the input name, with no aria-label over it", () => {
    const html = row()
    expect(html).toMatch(/<label for="([^"]+)"[^>]*>Broker password/)
    expect(html).not.toContain("new value\"")
  })
  it("ties an error to the input", () => {
    const html = row({ error: "too short" })
    const id = /<input[^>]* id="([^"]+)"/.exec(html)?.[1]
    expect(html).toContain(`aria-describedby="${id}-err"`)
    expect(html).toContain(`id="${id}-err"`)
  })
  it("asks before clearing, with Cancel focused, and does not offer Save while asking", () => {
    const html = row({ confirming: true })
    expect(html).toContain('aria-label="Confirm clearing Broker password"')
    expect(html).toContain("Clear the stored Broker password? Panopticon uses the environment or nothing after a restart.")
    expect(html).toMatch(/<button[^>]*autofocus[^>]*>Cancel/)
    expect(html).not.toContain("<input")
    expect(row()).not.toContain("Clear the stored")
  })
  it("sets the placeholder in sans", () => {
    expect(row()).toContain("placeholder:font-sans")
  })
})

describe("Clear stored value on a file-overridden row", () => {
  const over = val({ source: "file", filePath: "storage.retention.resolved_days", overridden: true })
  it("is one button until it is pressed", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={over} onChange={noop} onClear={noop} />)
    expect(html).toContain("Clear stored value")
    expect(html).not.toContain("Confirm clearing")
  })
  it("asks first, with Cancel focused", () => {
    const html = renderToStaticMarkup(<SettingRow k={retention} r={over} onChange={noop} onClear={noop} confirming />)
    expect(html).toContain('aria-label="Confirm clearing the stored Keep resolved issues for (days)"')
    expect(html).toContain("The file keeps setting it.")
    expect(html).toMatch(/<button[^>]*autofocus[^>]*>Cancel/)
  })
})
