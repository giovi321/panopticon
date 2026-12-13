import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { AgentRowView, FILE_CHANGED_LINE, OLD_AGENT_LINE, ownerLine, sinkText, WAITING_LINE, type AgentRow } from "@/agents-settings"

const text = (row: AgentRow) => renderToStaticMarkup(<AgentRowView row={row} />).replaceAll("&#x27;", "'")
const published: AgentRow = {
  node: "host1",
  version: "v1.6.0",
  publishesConfig: true,
  receivedAt: "2026-12-07T10:00:00Z",
  config: { config_path: "/etc/server-status/config.yaml", loaded_at: "2026-12-07T09:58:31Z", file_changed: false, config: { sinks: [{ type: "mqtt", host: "192.0.2.5", port: 1883 }] } },
}

describe("agent config rows", () => {
  it("says where a published config is changed", () => {
    const html = text(published).replace(/<[^>]+>/g, "")
    expect(html).toContain("Set in the agent's config file on this host (/etc/server-status/config.yaml). Change it there and restart the agent")
    expect(text(published)).toContain('<span class="font-mono text-[0.75rem]">/etc/server-status/config.yaml</span>')
    expect(text(published)).not.toContain(FILE_CHANGED_LINE)
    expect(text(published)).toContain("mqtt 192.0.2.5:1883")
  })
  it("says an older agent does not publish its config", () => {
    const html = text({ node: "host2", version: "v1.5.0", publishesConfig: false })
    expect(html).toContain("Agent 1.6.0 or later publishes its config")
    expect(html).not.toContain("Set in the agent")
    expect(OLD_AGENT_LINE).toBe("Agent 1.6.0 or later publishes its config")
  })
  it("warns when the file changed since the agent started", () => {
    const html = text({ ...published, config: { ...(published.config as object), file_changed: true } })
    expect(html).toContain("Config file changed since the agent started; restart the agent to apply")
    expect(html).toContain('role="status"')
  })
  it("words the helpers", () => {
    expect(ownerLine("/x.yaml")).toBe("Set in the agent's config file on this host (/x.yaml). Change it there and restart the agent")
    expect(sinkText({ type: "http", url: "https://example.net/" })).toBe("http https://example.net/")
  })
  it("never throws on a payload of the wrong shape", () => {
    const html = text({
      node: "host3",
      publishesConfig: true,
      config: { config_path: 5, file_changed: "yes", loaded_at: [], config: { sinks: "x", parent: {}, state_dir: [], smart_tests: "on", rsnapshot: { configs: [{ path: 1, name: {} }, null] } } },
    })
    expect(html).toContain("not reported")
    expect(html).toContain("none")
    expect(html).not.toContain(FILE_CHANGED_LINE)
    expect(() => text({ node: "host4", publishesConfig: true, config: "text" })).not.toThrow()
    expect(() => text({ node: "host5", publishesConfig: true, config: { config: null } })).not.toThrow()
  })
  it("tells an agent that publishes to wait, and only an older agent to upgrade", () => {
    expect(text({ node: "host6", version: "v1.6.0", publishesConfig: true })).toContain(WAITING_LINE)
    expect(text({ node: "host6", version: "v1.6.0", publishesConfig: true })).not.toContain("1.6.0 or later")
    expect(text({ node: "host7", version: "v1.5.0", publishesConfig: false })).toContain(OLD_AGENT_LINE)
  })
  it("sets labels in sans and values in mono", () => {
    const html = text(published)
    expect(html).not.toMatch(/<dl[^>]*font-mono/)
    expect(html).toMatch(/<dd[^>]*><span class="font-mono/)
  })
})
