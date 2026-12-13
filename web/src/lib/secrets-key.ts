// The backup of the secrets key: the state GET /api/config reports, the words
// of the card, and the download. The key is only ever in the response body of
// the export, which becomes a file and is never kept in the page.

export type SecretsKeyState = {
  set: boolean
  keyId?: string
  reason?: string
  lastBackup?: { at: string; actor: string; keyId?: string }
  // The export is refused because auth.mode is none.
  signInRequired?: boolean
}

export const EXPORT_URL = "/api/config/secrets-key/export"
export const KEY_DOCS_URL = "https://giovi321.github.io/panopticon/admin-guide/configuration/#secrets"
export const CONFIRM_WARNING = "Anyone with this file can read every stored secret. Keep it in a password manager."
export const NO_BACKUP_WARNING = "The secrets key has not been backed up. If it is lost, every stored secret is lost and each one has to be entered again."

export const NO_EXPORT_WITHOUT_SIGN_IN = "Key export needs sign-in. With auth.mode none, copy PANOPTICON_SECRETS_KEY from the environment instead."

// countStored counts the secrets held in the database, those of list rows
// (list:<list>/<id>/<field>) included: all of them are sealed with the key.
export function countStored(secrets: Record<string, { source: string }> | undefined): number {
  return Object.values(secrets ?? {}).filter((x) => x.source === "db").length
}

export function backupFileName(keyId: string): string {
  return `panopticon-secrets-key-${keyId}.txt`
}

// needsBackupWarning is true while a key is set and no backup was recorded.
export function needsBackupWarning(s: SecretsKeyState | undefined): boolean {
  return !!s && s.set && !s.lastBackup
}

export type Download = { kind: "done"; fileName: string } | { kind: "failed"; message: string }

// downloadKeyBackup asks for the export with the confirmation flag (and the
// current password, which a local or environment session must give) and hands
// the answer to save as a file. It is only called after the confirmation.
export async function downloadKeyBackup(f: typeof fetch, save: (blob: Blob, fileName: string) => void, fallbackName: string, currentPassword = ""): Promise<Download> {
  let res: Response
  try {
    res = await f(EXPORT_URL, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(currentPassword ? { confirm: true, currentPassword } : { confirm: true }) })
  } catch {
    return { kind: "failed", message: "Panopticon could not be reached" }
  }
  if (!res.ok) {
    const data = (await res.json().catch(() => ({}))) as { error?: string }
    if (res.status === 429) {
      const wait = Number(res.headers.get("Retry-After"))
      const mins = Number.isFinite(wait) && wait > 0 ? Math.ceil(wait / 60) : 0
      // A locked account or address answers 429 with its own words; the rate limit gets the wait.
      if (data.error && !/too often/i.test(data.error)) return { kind: "failed", message: data.error }
      return { kind: "failed", message: `The key was downloaded too often. Try again${mins ? ` in ${mins} min` : " later"}` }
    }
    return { kind: "failed", message: data.error || `The download answered ${res.status}` }
  }
  const named = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1]
  const fileName = named && /^[\w.-]+$/.test(named) ? named : fallbackName
  save(await res.blob(), fileName)
  return { kind: "done", fileName }
}

// saveBlob starts the browser's download of a file.
export function saveBlob(blob: Blob, fileName: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement("a")
  a.href = url
  a.download = fileName
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
