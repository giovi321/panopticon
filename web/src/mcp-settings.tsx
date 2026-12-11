import { useState } from "react"
import { KeyRound, Plus } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Field, Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { CopyButton } from "@/components/copy-button"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import { checkName, createToken, deleteToken, registerCommand, type Created, type McpToken } from "@/lib/mcp"

function CodeBlock({ text, label }: { text: string; label: string }) {
  return (
    <div className="mt-2">
      <pre
        tabIndex={0}
        aria-label={label}
        className="overflow-x-auto whitespace-pre-wrap break-all border border-rule bg-sunk p-3 font-mono text-[0.8125rem] leading-5"
      >
        {text}
      </pre>
      <div className="mt-2">
        <CopyButton text={text} label="Copy" />
      </div>
    </div>
  )
}

// McpSection is Settings, MCP (#/settings/mcp): the bearer tokens of /mcp.
export function McpSection({ tick }: { tick: number }) {
  const [reload, setReload] = useState(0)
  const list = useJSON<McpToken[]>("/api/mcp/tokens", tick + reload * 1e6)
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState("")
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Created | null>(null)
  const [revoking, setRevoking] = useState<McpToken | null>(null)
  const [status, setStatus] = useState<{ ok: boolean; text: string } | null>(null)

  if (list.signedOut) return <SignInAgain />
  if (list.error && !list.data) {
    return (
      <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load the MCP tokens</p>
        <p className="mt-1 text-ink-2">{list.error}.</p>
      </div>
    )
  }
  const tokens = list.data ?? []
  const origin = location.origin
  const nameIssue = name ? checkName(name, tokens) : null

  const openAdd = () => {
    setName("")
    setError(null)
    setAdding(true)
  }
  const create = async () => {
    const p = checkName(name, tokens)
    if (p) {
      setError(p)
      return
    }
    setBusy(true)
    try {
      const c = await createToken(name)
      setAdding(false)
      setCreated(c)
      setReload((r) => r + 1)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const remove = async () => {
    if (!revoking) return
    setBusy(true)
    try {
      await deleteToken(revoking.id)
      setStatus({ ok: true, text: `Token ${revoking.name} deleted` })
      setRevoking(null)
      setReload((r) => r + 1)
    } catch (e) {
      setStatus({ ok: false, text: (e as Error).message })
      setRevoking(null)
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-labelledby="mcp-h" className="min-w-0 max-w-[60rem] space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="mcp-h" className="text-xl font-bold tracking-[-0.01em]">
            MCP
          </h2>
          <p className={status && !status.ok ? "mt-0.5 text-sm font-semibold text-blaze" : "mt-0.5 text-sm text-ink-2"} role="status">
            {status?.text ?? "Bearer tokens for the MCP server at /mcp. A token can read and change everything the MCP tools can."}
          </p>
        </div>
        <Button type="button" size="sm" onClick={openAdd}>
          <Plus aria-hidden />
          New token
        </Button>
      </div>

      <section aria-labelledby="mcp-tokens-h" className="border border-rule-strong bg-surface">
        <h3 id="mcp-tokens-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
          Tokens
        </h3>
        {!list.data ? (
          <div aria-hidden className="p-4">
            <span className="skeleton h-24!" />
          </div>
        ) : tokens.length === 0 ? (
          <p className="p-4 text-sm text-ink-2">No tokens yet. Create one per client, for example claude-code and triage.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Name</TableHead>
                <TableHead className="hidden sm:table-cell">Token</TableHead>
                <TableHead className="hidden sm:table-cell">Created</TableHead>
                <TableHead className="hidden sm:table-cell">Created by</TableHead>
                <TableHead>Last used</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tokens.map((t) => (
                <TableRow key={t.id}>
                  <TableCell className="font-mono text-[0.8125rem] font-semibold">
                    {t.name}
                  </TableCell>
                  <TableCell className="hidden font-mono text-[0.8125rem] sm:table-cell">{t.prefix}...</TableCell>
                  <TableCell className="tabular hidden font-mono text-[0.8125rem] sm:table-cell">{when(t.createdAt)}</TableCell>
                  <TableCell className="hidden text-[0.8125rem] sm:table-cell">{t.createdBy || "unknown"}</TableCell>
                  <TableCell className="tabular font-mono text-[0.8125rem]">{when(t.lastUsedAt) ?? "never"}</TableCell>
                  <TableCell className="text-right">
                    <Button type="button" variant="outline" size="sm" onClick={() => setRevoking(t)}>
                      Delete
                      <span className="sr-only"> {t.name}</span>
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      <section aria-labelledby="mcp-use-h" className="border border-rule-strong bg-surface p-4">
        <h3 id="mcp-use-h" className="text-[0.9375rem] font-bold">
          Register the server in Claude Code
        </h3>
        <p className="mt-1 text-sm text-ink-2">
          Run this on the machine that runs Claude Code, with the token from above in place of <span className="font-mono text-[0.8125rem]">pnp_...</span>.
        </p>
        <CodeBlock text={registerCommand(origin)} label="claude mcp add command" />
      </section>

      <Dialog open={adding} onClose={() => !busy && setAdding(false)} title="New MCP token" titleIcon={<KeyRound className="size-4" aria-hidden />}>
        <form
          className="space-y-4 p-4"
          onSubmit={(e) => {
            e.preventDefault()
            void create()
          }}
        >
          <Field id="mcp-name" label="Name" hint="One per client: claude-code, triage. Up to 64 characters: letters, digits, space, dot, dash and underscore." error={error ?? nameIssue ?? undefined}>
            {(a) => <Input {...a} value={name} onChange={(e) => { setName(e.target.value); setError(null) }} autoFocus autoComplete="off" spellCheck={false} />}
          </Field>
          <div className="flex gap-2">
            <Button type="submit" size="sm" disabled={busy || !name || !!nameIssue}>
              Create token
            </Button>
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setAdding(false)}>
              Cancel
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog open={!!created} onClose={() => setCreated(null)} title={created ? `Token ${created.name}` : "Token"} titleIcon={<KeyRound className="size-4" aria-hidden />}>
        {created && (
          <div className="space-y-4 p-4">
            <p role="alert" className="border border-ochre bg-sunk p-3 text-sm font-semibold">
              Copy the token now. You will not see it again; if you lose it, delete it and create another.
            </p>
            <div>
              <p className="text-[0.75rem] font-semibold text-ink-2">Token</p>
              <CodeBlock text={created.token} label="token" />
            </div>
            <div>
              <p className="text-[0.75rem] font-semibold text-ink-2">Claude Code</p>
              <CodeBlock text={registerCommand(origin, created.token)} label="claude mcp add command with the token" />
            </div>
            <Button type="button" size="sm" onClick={() => setCreated(null)}>
              I have copied it
            </Button>
          </div>
        )}
      </Dialog>

      <Dialog open={!!revoking} onClose={() => !busy && setRevoking(null)} title="Delete token">
        {revoking && (
          <div className="space-y-4 p-4">
            <p className="text-sm">
              Delete <span className="font-mono font-semibold">{revoking.name}</span>? Clients using it get a 401 at once. The name can be used again.
            </p>
            <div className="flex gap-2">
              <Button type="button" size="sm" className="bg-blaze text-surface hover:bg-blaze/88" disabled={busy} onClick={remove} autoFocus>
                Delete {revoking.name}
              </Button>
              <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setRevoking(null)}>
                Keep it
              </Button>
            </div>
          </div>
        )}
      </Dialog>
    </section>
  )
}
