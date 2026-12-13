import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { BackupBanner, SecretsKeyView, type CardProps } from "@/secrets-key-card"
import { backupFileName, countStored, downloadKeyBackup, EXPORT_URL, needsBackupWarning, type SecretsKeyState } from "@/lib/secrets-key"

const never: SecretsKeyState = { set: true, keyId: "0a1b2c3d4e5f6071" }
const done: SecretsKeyState = { set: true, keyId: "0a1b2c3d4e5f6071", lastBackup: { at: "2026-12-11T14:02:00Z", actor: "admin" } }
const none: SecretsKeyState = { set: false, reason: "unset" }
const base: Omit<CardProps, "state"> = { storedSecrets: 3, confirming: false, busy: false, result: null, onAsk: () => {}, onCancel: () => {}, onConfirm: () => {} }
const card = (state: SecretsKeyState, over: Partial<CardProps> = {}) => renderToStaticMarkup(<SecretsKeyView {...base} state={state} {...over} />)

describe("SecretsKeyView", () => {
  it("says when no key is set and links to the setup instructions, with no download", () => {
    const html = card(none)
    expect(html).toContain("No secrets key is set.")
    expect(html).toContain("How to set it")
    expect(html).toContain("admin-guide/configuration/#secrets")
    expect(html).not.toContain("Download key backup")
  })
  it("shows the key id and a key that was never backed up", () => {
    const html = card(never)
    expect(html).toContain("0a1b2c3d4e5f6071")
    expect(html).toMatch(/Last backup<\/dt><dd[^>]*>never</)
    expect(html).toContain("Download key backup")
  })
  it("shows when and by whom the key was last backed up", () => {
    expect(card(done)).toContain("by admin")
    expect(card(done)).not.toMatch(/Last backup<\/dt><dd[^>]*>never</)
  })
  it("asks for a confirmation with the warning before anything is downloaded", () => {
    expect(card(never)).not.toContain("Anyone with this file")
    const html = card(never, { confirming: true })
    expect(html).toContain("Anyone with this file can read every stored secret. Keep it in a password manager.")
    expect(html).toContain("Download key</button>")
    expect(html).toContain("panopticon-secrets-key-0a1b2c3d4e5f6071.txt")
  })
  it("words a failed download as an alert", () => {
    expect(card(never, { result: { kind: "failed", message: "Nope" } })).toMatch(/role="alert"[^>]*>Nope/)
  })
})

describe("BackupBanner", () => {
  it("shows only while a key is set and was never backed up", () => {
    expect(renderToStaticMarkup(<BackupBanner state={never} />)).toContain("has not been backed up")
    expect(renderToStaticMarkup(<BackupBanner state={done} />)).toBe("")
    expect(renderToStaticMarkup(<BackupBanner state={none} />)).toBe("")
    expect(renderToStaticMarkup(<BackupBanner state={undefined} />)).toBe("")
    expect(needsBackupWarning(never)).toBe(true)
  })
})

describe("downloadKeyBackup", () => {
  const ok = () => new Response("the file", { status: 200, headers: { "Content-Disposition": 'attachment; filename="panopticon-secrets-key-abc123.txt"' } })
  it("posts the confirmation flag and saves the answer under the file name it names", async () => {
    const f = vi.fn(async () => ok())
    const save = vi.fn()
    const r = await downloadKeyBackup(f as unknown as typeof fetch, save, "fallback.txt")
    expect(r).toEqual({ kind: "done", fileName: "panopticon-secrets-key-abc123.txt" })
    expect(f).toHaveBeenCalledWith(EXPORT_URL, expect.objectContaining({ method: "POST", body: JSON.stringify({ confirm: true }) }))
    expect(save).toHaveBeenCalledTimes(1)
  })
  it("falls back to the computed name for an odd header", async () => {
    const f = async () => new Response("x", { status: 200, headers: { "Content-Disposition": 'attachment; filename="../x"' } })
    expect(await downloadKeyBackup(f as unknown as typeof fetch, () => {}, backupFileName("id"))).toEqual({ kind: "done", fileName: "panopticon-secrets-key-id.txt" })
  })
  it("saves nothing on a refusal and words the limit", async () => {
    const save = vi.fn()
    const limited = async () => new Response(JSON.stringify({ error: "the key was exported too often; try again later" }), { status: 429, headers: { "Retry-After": "1800" } })
    const r = await downloadKeyBackup(limited as unknown as typeof fetch, save, "f.txt")
    expect(r).toEqual({ kind: "failed", message: "The key was downloaded too often. Try again in 30 min" })
    const nokey = async () => new Response(JSON.stringify({ error: "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here" }), { status: 412 })
    expect((await downloadKeyBackup(nokey as unknown as typeof fetch, save, "f.txt")).kind).toBe("failed")
    expect(save).not.toHaveBeenCalled()
  })
})

describe("sign-in off", () => {
  it("shows the sentence instead of the button when the export is refused for auth.mode none", () => {
    const html = card({ ...never, signInRequired: true })
    expect(html).toContain("Key export needs sign-in. With auth.mode none, copy PANOPTICON_SECRETS_KEY from the environment instead.")
    expect(html).not.toContain("Download key backup")
    expect(card(never)).toContain("Download key backup")
  })
})

describe("countStored", () => {
  it("counts the secrets of list rows with the others, and leaves out env and default ones", () => {
    expect(
      countStored({
        "triage.claudeapi.api_key_env": { source: "db" },
        "list:ingest.senders/host1/token_env": { source: "db" },
        "mqtt.password": { source: "env" },
        "ntfy.token": { source: "default" },
      }),
    ).toBe(2)
    expect(countStored(undefined)).toBe(0)
  })
})

describe("BackupBanner without sign-in", () => {
  it("offers no action and gives the refusal sentence", () => {
    const html = renderToStaticMarkup(<BackupBanner state={{ ...never, signInRequired: true }} />)
    expect(html).toContain("has not been backed up")
    expect(html).not.toContain("Back up the key")
    expect(html).toContain("Key export needs sign-in.")
    expect(renderToStaticMarkup(<BackupBanner state={never} />)).toContain("Back up the key")
  })
})

describe("key export password", () => {
  it("asks for the current password in the confirmation of a local or environment admin", () => {
    const html = card(never, { confirming: true, askPassword: true, password: "" })
    expect(html).toContain("Your current password")
    expect(/<button[^>]*>Download key<\/button>/.exec(html)?.[0]).toMatch(/\sdisabled=""/)
    expect(/<button[^>]*>Download key<\/button>/.exec(card(never, { confirming: true, askPassword: true, password: "x" }))?.[0]).not.toMatch(/\sdisabled=""/)
  })
  it("does not ask a provider admin", () => {
    expect(card(never, { confirming: true })).not.toContain("Your current password")
  })
  it("sends currentPassword in the body only when given", async () => {
    const f = vi.fn(async () => new Response("k", { status: 200 }))
    await downloadKeyBackup(f as unknown as typeof fetch, vi.fn(), "x.txt", "a long current password")
    expect((f.mock.calls[0] as unknown as [string, RequestInit])[1].body).toBe(JSON.stringify({ confirm: true, currentPassword: "a long current password" }))
  })
})

describe("key export refused with 429", () => {
  it("uses the server's words for a lockout and its own for the rate limit", async () => {
    const locked = async () => new Response(JSON.stringify({ error: "This account is locked until 14:20" }), { status: 429, headers: { "Retry-After": "900" } })
    expect(await downloadKeyBackup(locked as unknown as typeof fetch, vi.fn(), "x.txt", "a password")).toEqual({ kind: "failed", message: "This account is locked until 14:20" })
    const limited = async () => new Response(JSON.stringify({ error: "the key was exported too often; try again later" }), { status: 429, headers: { "Retry-After": "1800" } })
    expect(await downloadKeyBackup(limited as unknown as typeof fetch, vi.fn(), "x.txt")).toEqual({ kind: "failed", message: "The key was downloaded too often. Try again in 30 min" })
  })
})
