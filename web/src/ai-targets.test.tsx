import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { TargetsPage } from "@/ai-targets"
import { TargetEditor, ToolsConfirm } from "@/ai-target-editor"
import type { TargetView } from "@/lib/ai"

const file: TargetView = { id: "host1", source: "file", hidden: false, config: { type: "ssh-agent", enabled: true, ssh: { host: "host1.example.net", user: "triage", command: "/home/triage/run.sh" } }, apiKeySet: false, sshKeySet: false, pinnedFingerprint: "SHA256:abc" }
const stored: TargetView = { id: "cloud1", source: "db", hidden: false, config: { type: "openai", enabled: true, daily_cap_usd: 5, api: { model: "model-a" } }, apiKeySet: true, sshKeySet: false, updatedAt: "2026-12-12T10:00:00Z", updatedBy: "admin", spendTodayUsd: 0.42 }
const page = { secretsAvailable: true, secretsReason: "", allow: { list: ["api.anthropic.com"], editable: true, source: "db" }, onChanged: () => {} }

describe("TargetsPage", () => {
  it("shows a file target read only with its source and no inputs", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[file]} />)
    expect(html).toContain("Set in the config file (ai.targets). Change it there")
    expect(html).toContain("file: ai.targets")
    expect(html).toContain("Move to database")
    expect(html).not.toContain("<input")
    expect(html).not.toContain(">Edit<")
  })
  it("says the cap of a coding agent cannot be enforced", () => {
    expect(renderToStaticMarkup(<TargetsPage {...page} targets={[file]} />)).toContain("The cap cannot be enforced")
  })
  it("shows a stored target with its cap and today's spend", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[stored]} />)
    expect(html).toContain("cap USD 5.00 per day, USD 0.42 today")
    expect(html).toContain(">Edit<")
    expect(html).toContain("by admin")
  })
  it("flags an enabled target whose host is not in network.allow", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[stored]} />)
    expect(html).toContain("api.openai.com is not in network.allow")
  })
  it("says a saved target is hidden behind a file target of the same id", () => {
    const hidden = { ...stored, id: "host1", hidden: true }
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[file, hidden]} />)
    expect(html).toContain("is hidden behind this one")
    expect(html).toContain("Hidden: the config file declares a target with this id")
  })
})

const editorProps = { takenIds: [], secretsAvailable: true, secretsReason: "", onSaved: () => {}, onChanged: () => {}, onCancel: () => {} }

describe("TargetEditor", () => {
  it("shows the validation message when a paid target is enabled with cap 0", () => {
    const v: TargetView = { ...stored, config: { type: "anthropic", enabled: true, api: { model: "model-a" } } }
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="anthropic" view={v} />)
    expect(html).toContain("A paid target needs a daily cap above 0 USD before it can be enabled")
    expect(html).toMatch(/<button[^>]*\sdisabled=""[^>]*>Save target/)
  })
  it("keeps the API key write only", () => {
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="anthropic" view={stored} />)
    expect(html).toContain('type="password"')
    expect(html).toContain("A key is stored")
  })
  it("states the cap cannot be enforced for an unpriced custom endpoint", () => {
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="openai-compatible" view={null} />)
    expect(html).toContain("The cap cannot be enforced without prices")
  })
  it("a new ssh-agent asks to save first and has no key button state of its own", () => {
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="ssh-agent" view={null} />)
    expect(html).toContain("Save the target first")
  })
  it("marks read-write and offers the three tool modes", () => {
    const v: TargetView = { ...stored, config: { type: "anthropic", api: { model: "m", tools: "read-write" } } }
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="anthropic" view={v} />)
    expect(html).toContain("this target may change things")
    expect(html).toContain("<option value=\"read-write\" selected")
  })
  it("the read-write confirmation is a two-step dialog with Cancel first", () => {
    const html = renderToStaticMarkup(<ToolsConfirm open onCancel={() => {}} onConfirm={() => {}} />)
    expect(html).toContain("Allow this target to write?")
    expect(html.indexOf(">Cancel<")).toBeLessThan(html.indexOf(">Allow writes<"))
  })
})
