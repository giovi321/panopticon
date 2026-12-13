import { isValidElement, type ReactElement, type ReactNode } from "react"
import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { AllowDialogView, TargetRow, TargetsPage, capLine, storedLine } from "@/ai-targets"
import { TargetEditor, ToolsConfirm } from "@/ai-target-editor"
import { LoadFailure } from "@/components/load-failure"
import { BAD_SECRETS_KEY, NO_SECRETS_KEY } from "@/lib/config"
import type { TargetView } from "@/lib/ai"

const file: TargetView = { id: "host1", source: "file", hidden: false, config: { type: "ssh-agent", enabled: true, ssh: { host: "host1.example.net", user: "triage", command: "/home/triage/run.sh" } }, apiKeySet: false, sshKeySet: false, pinnedFingerprint: "SHA256:abc" }
const stored: TargetView = { id: "cloud1", source: "db", hidden: false, config: { type: "openai", enabled: true, daily_cap_usd: 5, api: { model: "model-a" } }, apiKeySet: true, sshKeySet: false, updatedAt: "2026-12-12T10:00:00Z", updatedBy: "admin", spendTodayUsd: 0.42 }
const page = { secretsAvailable: true, secretsReason: "", allow: { list: ["api.anthropic.com"], editable: true, source: "db" }, onChanged: () => {} }

describe("TargetsPage", () => {
  it("shows a file target read only with its source and no inputs", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[file]} />)
    expect(html).toContain('Set in the config file (<span class="font-mono">ai.targets</span>). Change it there')
    expect(html).toContain("file: ai.targets")
    expect(html).toContain("Move to database")
    expect(html).not.toContain("<input")
    expect(html).not.toContain(">Edit<")
  })
  it("says on the row that an unmetered target counts runs only, once", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[file]} />)
    expect(html).toContain("no cap (runs counted, cost unknown)")
    expect(html).not.toContain("The cap cannot be enforced")
  })
  it("words the cap of an unmetered target that has one", () => {
    expect(capLine({ ...file, config: { ...file.config, daily_cap_usd: 3 } })).toBe("cap USD 3.00 per day, not enforced, counts runs only")
    expect(capLine(stored)).toBe("cap USD 5.00 per day, USD 0.42 today")
  })
  it("writes the stored line without a dangling comma", () => {
    expect(storedLine({})).toBe("stored")
    expect(storedLine({ updatedBy: "admin" })).toBe("stored by admin")
    expect(storedLine({ updatedAt: "2026-12-12T10:00:00Z", updatedBy: "admin" })).toMatch(/^stored, .+ by admin$/)
    expect(renderToStaticMarkup(<TargetsPage {...page} targets={[{ ...stored, updatedAt: undefined, updatedBy: undefined }]} />)).not.toContain("stored,<")
  })
  it("says why Move to database is disabled", () => {
    const row = (reason: string) => renderToStaticMarkup(<TargetRow v={file} shadowed={false} open={false} proposal={null} secretsAvailable={false} secretsReason={reason} onEdit={() => {}} onRemove={() => {}} onMove={() => {}} onAllow={() => {}} />)
    expect(row("missing")).toContain(NO_SECRETS_KEY)
    expect(row("invalid")).toContain(BAD_SECRETS_KEY)
    expect(row("missing")).toMatch(/<button[^>]*disabled[^>]*>Move to database/)
  })
  it("sets a pinned fingerprint in Mono", () => {
    expect(renderToStaticMarkup(<TargetsPage {...page} targets={[file]} />)).toContain('<span class="break-all font-mono">SHA256:abc</span>')
  })
  it("keeps the heading when the targets do not load", () => {
    const html = renderToStaticMarkup(<LoadFailure id="ai-targets-h" title="AI targets" intro="Where the tasks run." what="the AI targets" message="database is locked" />)
    expect(html).toContain("<h2")
    expect(html).toContain("AI targets")
    expect(html).toContain("Could not load the AI targets")
    expect(html).toContain("database is locked. This page retries every 30 s.")
  })
  it("offers no Edit for a saved target hidden behind a file target, only Remove", () => {
    const hidden = { ...stored, id: "host1", hidden: true }
    const html = renderToStaticMarkup(<TargetRow v={hidden} shadowed={false} open={false} proposal={null} secretsAvailable secretsReason="" onEdit={() => {}} onRemove={() => {}} onMove={() => {}} onAllow={() => {}} />)
    expect(html).not.toContain(">Edit<")
    expect(html).toContain(">Remove<")
  })
  it("proposes the loopback address for a local model, not localhost", () => {
    const local: TargetView = { id: "local1", source: "db", hidden: false, config: { type: "ollama", enabled: true, api: { model: "m", endpoint: "http://localhost:11434" } }, apiKeySet: false, sshKeySet: false }
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[local]} />)
    expect(html).toContain("Add 127.0.0.1")
    expect(html).not.toContain("Add localhost")
    expect(html).toContain("may be refused")
  })
  it("says nothing about an address inside a listed range", () => {
    const ip: TargetView = { id: "local2", source: "db", hidden: false, config: { type: "ollama", enabled: true, api: { model: "m", endpoint: "http://192.0.2.7:11434" } }, apiKeySet: false, sshKeySet: false }
    expect(renderToStaticMarkup(<TargetsPage {...page} allow={{ ...page.allow, list: ["192.0.2.0/24"] }} targets={[ip]} />)).not.toContain("network.allow")
  })
  it("shows a stored target with its cap and today's spend", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[stored]} />)
    expect(html).toContain("cap USD 5.00 per day, USD 0.42 today")
    expect(html).toContain(">Edit<")
    expect(html).toContain("by admin")
  })
  it("flags an enabled target whose host is not in network.allow", () => {
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[stored]} />)
    expect(html).toContain("api.openai.com is not named in network.allow")
  })
  it("says a saved target is hidden behind a file target of the same id", () => {
    const hidden = { ...stored, id: "host1", hidden: true }
    const html = renderToStaticMarkup(<TargetsPage {...page} targets={[file, hidden]} />)
    expect(html).toContain("is hidden behind this one")
    expect(html).toContain("Hidden: the config file declares a target with this id")
  })
})

const editorProps = { takenIds: [], secretsAvailable: true, secretsReason: "", onSaved: () => {}, onChanged: () => {}, onCancel: () => {} }

// find walks an element tree without a DOM and returns the elements that match.
function find(node: ReactNode, test: (e: ReactElement<Record<string, unknown>>) => boolean, out: ReactElement<Record<string, unknown>>[] = []) {
  if (Array.isArray(node)) node.forEach((n) => find(n, test, out))
  else if (isValidElement<Record<string, unknown>>(node)) {
    if (test(node)) out.push(node)
    find(node.props.children as ReactNode, test, out)
    find(node.props.footer as ReactNode, test, out)
  }
  return out
}
const buttonText = (label: string) => (e: ReactElement<Record<string, unknown>>) => e.props.children === label && typeof e.props.onClick === "function"

describe("read-write confirmation", () => {
  it("Cancel and Allow writes call their own handlers, and Cancel holds the focus mark", () => {
    const onCancel = vi.fn()
    const onConfirm = vi.fn()
    const tree = ToolsConfirm({ open: true, onCancel, onConfirm })
    const [cancel] = find(tree, buttonText("Cancel"))
    const [allow] = find(tree, buttonText("Allow writes"))
    expect(cancel.props["data-autofocus"]).toBe(true)
    expect(allow.props["data-autofocus"]).toBeUndefined()
    ;(cancel.props.onClick as () => void)()
    expect(onCancel).toHaveBeenCalledOnce()
    expect(onConfirm).not.toHaveBeenCalled()
    ;(allow.props.onClick as () => void)()
    expect(onConfirm).toHaveBeenCalledOnce()
  })
})

describe("TargetEditor", () => {
  it("keeps the stored-key hint while the endpoint host is unchanged", () => {
    const v: TargetView = { ...stored, config: { type: "openai-compatible", enabled: true, api: { model: "m", endpoint: "https://llm.example.net/v1" } } }
    const html = renderToStaticMarkup(<TargetEditor {...editorProps} type="openai-compatible" view={v} />)
    expect(html).toContain("A key is stored. Leave empty to keep it")
    expect(html).not.toContain("saving clears the stored key")
  })
  it("hints the price requirement for the providers that need prices", () => {
    for (const type of ["anthropic", "openai"] as const) expect(renderToStaticMarkup(<TargetEditor {...editorProps} type={type} view={null} />)).toContain("unless the model has known prices")
    expect(renderToStaticMarkup(<TargetEditor {...editorProps} type="openrouter" view={null} />)).not.toContain("known prices")
  })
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

describe("on and off marks", () => {
  it("marks off with the same badge shape as on", () => {
    const row = (enabled: boolean) => renderToStaticMarkup(<TargetRow v={{ ...stored, config: { ...stored.config, enabled } }} shadowed={false} open={false} proposal={null} secretsAvailable secretsReason="" onEdit={() => {}} onRemove={() => {}} onMove={() => {}} onAllow={() => {}} />)
    const shape = (html: string, word: string) => new RegExp(`<span class="[^"]*rounded-sm[^"]*">${word}</span>`).test(html)
    expect(shape(row(true), "on")).toBe(true)
    expect(shape(row(false), "off")).toBe(true)
  })
})

describe("AllowDialogView", () => {
  it("closes through the same handler from Cancel and from the dialog, so the error is cleared both ways", () => {
    const close = vi.fn()
    const tree = AllowDialogView({ proposal: { host: "api.example.net", entry: "api.example.net", reason: "" }, allow: { list: [], editable: true, source: "db" }, busy: false, error: "the request answered 500", onClose: close, onAdd: () => {} })
    const [cancel] = find(tree, buttonText("Cancel"))
    ;(cancel.props.onClick as () => void)()
    ;((tree as ReactElement<{ onClose: () => void }>).props.onClose)()
    expect(close).toHaveBeenCalledTimes(2)
  })
})
