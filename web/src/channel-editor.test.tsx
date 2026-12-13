import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, type Me } from "@/lib/role"
import { ChannelEditor } from "@/channel-editor"
import { ChannelsSection, Detail } from "@/channels"
import type { Channel } from "@/lib/channels"

beforeAll(() => {
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})

const as = (role: "admin" | "viewer", node: React.ReactNode) => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(<MeContext.Provider value={me}>{node}</MeContext.Provider>)
}

const row = { id: "tg", type: "telegram", enabled: true, events: ["raised"], settings: { chat_id: "-100123", token_env: "secret:list:channels/tg/settings.token_env" } }
const base = { items: [{ id: "tg", source: "db" as const, hidden: false, config: row }], others: [], catalog: [{ name: "all", label: "Every event" }, { name: "raised", label: "Raised" }], secretsAvailable: true, secretsReason: "", onSaved: () => {} }

describe("channel editor", () => {
  it("edits a saved channel without showing its secret", () => {
    const html = as("admin", <ChannelEditor saved={{ id: "tg", row }} {...base} />)
    expect(html).toContain("Save channel")
    expect(html).toContain("Delete")
    expect(html).toContain("A stored secret")
    expect(html).not.toContain("secret:list:channels")
    expect(html).toContain("-100123")
    expect(html).toContain("Every event")
    // id and type are fixed once saved
    expect(html).not.toContain("Channel id")
  })
  it("adds a channel with its type and id", () => {
    const html = as("admin", <ChannelEditor saved={null} {...base} />)
    expect(html).toContain("Channel id")
    for (const t of ["telegram", "webhook", "mqtt", "vault"]) expect(html).toContain(`>${t}</button>`)
    expect(html).toContain("Add channel")
    expect(html).toContain("Fill in the channel id first")
  })
  it("falls back to typed events without the event list", () => {
    const html = as("admin", <ChannelEditor saved={{ id: "tg", row }} {...base} catalog={null} />)
    expect(html).toContain("raised")
    expect(html).toContain(`placeholder="Add"`)
  })
})

describe("channels page", () => {
  const c: Channel = { id: "ops", type: "webhook", enabled: true, events: ["all"], trackedOnly: false, settings: {}, source: "file" }
  it("shows a file channel read only with its source", () => {
    const html = as("admin", <Detail c={c} tick={0} rules={[]} onTest={() => {}} origin="file" />)
    expect(html).toContain("Set in the config file (channels). Change it there")
    expect(html).not.toContain("Save channel")
    expect(html).toContain("Send a test message")
  })
  it("gives a viewer no edit controls", () => {
    const view = as("viewer", <ChannelsSection tick={0} />)
    expect(view).not.toContain("Add channel")
    expect(view).not.toContain("Channels are set in the config file")
  })
})
