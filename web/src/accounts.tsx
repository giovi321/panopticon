import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react"
import { MoreHorizontal, Plus } from "lucide-react"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input, Select } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ConfirmPanel } from "@/components/confirm-panel"
import { CopyButton } from "@/components/copy-button"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { useMe } from "@/lib/role"
import {
  ACTION_LABEL,
  CONFIRMED,
  accountsApi,
  confirmLabel,
  confirmText,
  dayTime,
  menuActions,
  methodWord,
  sourceWord,
  stateWord,
  withHead,
  type AccountUser,
  type AuthEvent,
  type UserAction,
} from "@/lib/accounts"
import { cn } from "@/lib/utils"

// Settings, Accounts: the users of this Panopticon and the sign-in log.

export type Pending = { id: string; action: UserAction }
export type Shown = { username: string; password: string }

export type UsersViewProps = {
  users: AccountUser[]
  self: string
  pending: Pending | null
  busy: boolean
  error: string | null
  shown: Shown | null
  onPick: (u: AccountUser, a: UserAction) => void
  onConfirm: () => void
  onCancelPending: () => void
  onDismissShown: () => void
  adding: boolean
  onAdd: () => void
  add: ReactNode
}

function StateText({ u }: { u: AccountUser }) {
  const s = stateWord(u)
  return (
    <span className={cn("text-[0.8125rem]", s.tone === "locked" && "font-semibold text-ochre", s.tone === "disabled" && "text-ink-2", s.tone === "active" && "text-ink-3")}>
      {s.text}
    </span>
  )
}

function RowMenu({ u, isSelf, onPick }: { u: AccountUser; isSelf: boolean; onPick: (u: AccountUser, a: UserAction) => void }) {
  const items = menuActions(u, isSelf)
  if (items.length === 0) return null
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`Actions for ${u.username}`}
        data-menu-for={u.id}
        className="inline-flex size-11 items-center justify-center rounded-sm text-ink-2 hover:bg-sunk hover:text-ink data-[state=open]:bg-sunk sm:size-8"
      >
        <MoreHorizontal className="size-4" aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-52">
        {items.map((a) => (
          <div key={a}>
            {a === "delete" && <DropdownMenuSeparator />}
            <DropdownMenuItem onSelect={() => onPick(u, a)} className="max-sm:h-11">
              {ACTION_LABEL[a]}
            </DropdownMenuItem>
          </div>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function Confirm({ u, action, busy, onConfirm, onCancel }: { u: AccountUser; action: UserAction; busy: boolean; onConfirm: () => void; onCancel: () => void }) {
  return (
    <ConfirmPanel
      label={`Confirm: ${ACTION_LABEL[action]} ${u.username}`}
      confirm={confirmLabel(action, u)}
      disabled={busy}
      onConfirm={onConfirm}
      onCancel={onCancel}
      className="max-w-[40rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
    >
      <p>{confirmText(action, u)}</p>
    </ConfirmPanel>
  )
}

// OneTime shows a password the one time the server sends it.
export function OneTime({ shown, onDismiss }: { shown: Shown; onDismiss: () => void }) {
  const head = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    head.current?.focus()
  }, [])
  return (
    <div role="group" aria-label="New password" className="mb-4 max-w-[40rem] border border-rule-strong bg-sunk p-4 text-[0.875rem]">
      <p ref={head} tabIndex={-1} className="font-semibold outline-none">
        New password for <span className="font-mono">{shown.username}</span>
      </p>
      <p className="mt-1 text-ink-2">Copy it now and give it to them. It is not shown again. They must change it at the next sign-in.</p>
      <p className="mt-2 break-all border border-rule-strong bg-surface px-2.5 py-2 font-mono text-[0.9375rem] font-medium tabular">{shown.password}</p>
      <div className="mt-2 flex flex-wrap gap-2">
        <CopyButton text={shown.password} label="Copy password" />
        <Button type="button" size="sm" variant="ghost" onClick={onDismiss}>
          I have copied it
        </Button>
      </div>
    </div>
  )
}

export function UsersView(p: UsersViewProps) {
  const pendingUser = p.pending ? p.users.find((u) => u.id === p.pending!.id) : undefined
  const confirm = (u: AccountUser) =>
    p.pending && pendingUser && pendingUser.id === u.id ? (
      <Confirm u={u} action={p.pending.action} busy={p.busy} onConfirm={p.onConfirm} onCancel={p.onCancelPending} />
    ) : null
  const isSelf = (u: AccountUser) => u.username.toLowerCase() === p.self.toLowerCase()
  return (
    <section aria-labelledby="users-h" className="min-w-0">
      <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
        <h3 id="users-h" className="text-base font-bold">
          Users
        </h3>
        <span className="text-[0.8125rem] text-ink-2">
          <span className="tabular font-mono font-semibold text-ink">{p.users.length}</span> {p.users.length === 1 ? "account" : "accounts"}
        </span>
        {!p.adding && (
          <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={p.onAdd}>
            <Plus aria-hidden /> Add user
          </Button>
        )}
      </div>
      {p.shown && <OneTime shown={p.shown} onDismiss={p.onDismissShown} />}
      {p.adding && p.add}
      {p.error && (
        <p role="alert" className="mb-3 text-[0.8125rem] font-semibold text-blaze">
          {p.error}
        </p>
      )}

      <div className="hidden border border-rule-strong bg-surface md:block">
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead>Username</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Source</TableHead>
              <TableHead>Last sign-in</TableHead>
              <TableHead>State</TableHead>
              <TableHead className="w-12 text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {p.users.map((u) => (
              <RowGroup key={u.id} confirm={confirm(u)}>
                <TableCell className="h-10 font-mono text-[0.8125rem] font-medium">
                  {u.username}
                  {isSelf(u) && <span className="ml-2 font-sans text-[0.75rem] font-normal text-ink-3">you</span>}
                </TableCell>
                <TableCell className="text-[0.8125rem]">{u.role}</TableCell>
                <TableCell className="text-[0.8125rem]">{sourceWord(u.source)}</TableCell>
                <TableCell className="text-[0.8125rem] text-ink-2">
                  {u.lastSignInAt ? <span className="tabular font-mono">{dayTime(u.lastSignInAt)}</span> : <span className="text-ink-3">never</span>}
                </TableCell>
                <TableCell>{u.readOnly ? <span className="text-[0.8125rem] text-ink-2">Change it in the environment</span> : <StateText u={u} />}</TableCell>
                <TableCell className="text-right">
                  <RowMenu u={u} isSelf={isSelf(u)} onPick={p.onPick} />
                </TableCell>
              </RowGroup>
            ))}
          </TableBody>
        </Table>
      </div>

      <ul className="border border-rule-strong bg-surface md:hidden">
        {p.users.map((u) => (
          <li key={u.id} className="border-b border-rule px-3 py-2 last:border-b-0">
            <div className="flex items-center gap-2">
              <div className="min-w-0 flex-1">
                <p className="flex flex-wrap items-baseline gap-x-2">
                  <span className="break-all font-mono text-[0.875rem] font-medium">{u.username}</span>
                  <span className="text-[0.8125rem] font-semibold text-ink-2">{u.role}</span>
                  {isSelf(u) && <span className="text-[0.75rem] text-ink-3">you</span>}
                </p>
                <p className="mt-0.5 flex flex-wrap items-baseline gap-x-2 text-[0.75rem] text-ink-2">
                  <span>{sourceWord(u.source)}</span>
                  {u.readOnly ? <span>Change it in the environment</span> : <StateText u={u} />}
                  {!u.readOnly && (u.lastSignInAt ? <span>last <span className="tabular font-mono">{dayTime(u.lastSignInAt)}</span></span> : <span className="text-ink-3">never signed in</span>)}
                </p>
              </div>
              <RowMenu u={u} isSelf={isSelf(u)} onPick={p.onPick} />
            </div>
            {confirm(u) && <div className="mt-2">{confirm(u)}</div>}
          </li>
        ))}
      </ul>
    </section>
  )
}

// RowGroup is a table row and, when a confirmation is open, the row under it.
function RowGroup({ confirm, children }: { confirm: ReactNode; children: ReactNode }) {
  return (
    <>
      <TableRow>{children}</TableRow>
      {confirm && (
        <TableRow className="hover:bg-transparent">
          <TableCell colSpan={6} className="py-2">
            {confirm}
          </TableCell>
        </TableRow>
      )}
    </>
  )
}

// ---- add user ----

export function AddUserPanel({ onDone, onCancel, onCreated }: { onDone: () => void; onCancel: () => void; onCreated: (s: Shown | null) => void }) {
  const id = useId()
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") onCancel()
    }
    window.addEventListener("keydown", key)
    return () => window.removeEventListener("keydown", key)
  }, [onCancel])
  const [username, setUsername] = useState("")
  const [role, setRole] = useState("viewer")
  const [generate, setGenerate] = useState(true)
  const [password, setPassword] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const submit = async () => {
    setBusy(true)
    setError(null)
    const r = await accountsApi.create(fetch, { username: username.trim(), role, ...(generate ? { generate: true } : { password }) })
    setBusy(false)
    if (!r.ok) {
      setError(r.message)
      return
    }
    onCreated(r.data.password ? { username: r.data.username, password: r.data.password } : null)
    onDone()
  }
  return (
    <>
    <div aria-hidden className="fixed inset-0 z-10 bg-ground/60 sm:hidden" onClick={onCancel} />
    <form
      aria-label="Add user"
      className="mb-4 max-w-[40rem] space-y-3 border border-rule-strong bg-surface p-4 max-sm:fixed max-sm:inset-x-0 max-sm:bottom-0 max-sm:z-20 max-sm:max-w-none max-sm:border-x-0 max-sm:border-b-0"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_9rem]">
        <div>
          <label htmlFor={`${id}-u`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
            Username
          </label>
          <Input id={`${id}-u`} autoFocus autoComplete="off" spellCheck={false} autoCapitalize="none" value={username} onChange={(e) => setUsername(e.target.value)} />
        </div>
        <div>
          <label htmlFor={`${id}-r`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
            Role
          </label>
          <Select id={`${id}-r`} value={role} onChange={(e) => setRole(e.target.value)}>
            <option value="viewer">viewer</option>
            <option value="admin">admin</option>
          </Select>
        </div>
      </div>
      <fieldset>
        <legend className="mb-1 text-[0.75rem] font-semibold text-ink-2">Password</legend>
        <div className="flex flex-wrap gap-x-5 gap-y-1 text-[0.875rem]">
          <label className="inline-flex min-h-8 items-center gap-2">
            <input type="radio" name={`${id}-g`} checked={generate} onChange={() => setGenerate(true)} />
            Generate one, shown once
          </label>
          <label className="inline-flex min-h-8 items-center gap-2">
            <input type="radio" name={`${id}-g`} checked={!generate} onChange={() => setGenerate(false)} />
            Type one
          </label>
        </div>
        {!generate && (
          <>
            <Input type="password" aria-label="Password" autoComplete="new-password" className="mt-1.5 max-w-[24rem]" value={password} onChange={(e) => setPassword(e.target.value)} />
            <p className="mt-1 text-[0.75rem] text-ink-3">12 to 256 characters, not the username, not a common password.</p>
          </>
        )}
      </fieldset>
      {error && (
        <p role="alert" className="text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" disabled={busy || !username.trim() || (!generate && !password)}>
          {busy ? "Adding" : "Add user"}
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
    </>
  )
}

// ---- activity ----

const EVENT_WORD = (e: string) => e.replace(/_/g, " ")

export function ActivityView({ events, more, loading, onMore }: { events: AuthEvent[]; more: boolean; loading: boolean; onMore: () => void }) {
  return (
    <section aria-labelledby="activity-h" className="min-w-0">
      <h3 id="activity-h" className="mb-3 text-base font-bold">
        Sign-in activity
      </h3>
      {events.length === 0 ? (
        <p className="border border-rule-strong bg-surface px-4 py-3 text-[0.875rem] text-ink-2">
          <span className="block font-semibold text-ink">No sign-in events yet</span>
          <span className="mt-0.5 block">Sign-ins, lockouts and account changes appear here.</span>
        </p>
      ) : (
        <>
          <div className="hidden border border-rule-strong bg-surface md:block">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead>When</TableHead>
                  <TableHead>Event</TableHead>
                  <TableHead>Account</TableHead>
                  <TableHead>Method</TableHead>
                  <TableHead>From</TableHead>
                  <TableHead>Outcome</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((e) => (
                  <TableRow key={e.id}>
                    <TableCell className="h-10 whitespace-nowrap font-mono text-[0.8125rem] tabular text-ink-2">{dayTime(e.at)}</TableCell>
                    <TableCell className="text-[0.8125rem]">
                      {EVENT_WORD(e.event)}
                      {e.detail && <span className="block text-[0.75rem] text-ink-3">{e.detail}</span>}
                    </TableCell>
                    <TableCell className="font-mono text-[0.8125rem]">{e.subject || e.actor || ""}</TableCell>
                    <TableCell className="text-[0.8125rem] text-ink-2">{methodWord(e.method)}</TableCell>
                    <TableCell className="font-mono text-[0.8125rem] text-ink-2">{e.remote || ""}</TableCell>
                    <TableCell className={cn("text-[0.8125rem]", e.outcome === "failed" ? "font-semibold text-ochre" : "text-ink-2")}>{e.outcome}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          <ul className="border border-rule-strong bg-surface md:hidden">
            {events.map((e) => (
              <li key={e.id} className="border-b border-rule px-3 py-2 last:border-b-0">
                <p className="flex flex-wrap items-baseline gap-x-2 text-[0.8125rem]">
                  <span className="font-semibold">{EVENT_WORD(e.event)}</span>
                  <span className="font-mono">{e.subject || e.actor || ""}</span>
                  <span className={cn(e.outcome === "failed" ? "font-semibold text-ochre" : "text-ink-2")}>{e.outcome}</span>
                </p>
                <p className="mt-0.5 font-mono text-[0.75rem] tabular text-ink-2">
                  {dayTime(e.at)}
                  {e.remote ? ` · ${e.remote}` : ""}
                </p>
              </li>
            ))}
          </ul>
          {more && (
            <Button type="button" variant="outline" size="sm" className="mt-3" disabled={loading} onClick={onMore}>
              {loading ? "Loading" : "Older events"}
            </Button>
          )}
        </>
      )}
    </section>
  )
}

// ---- section ----

function ActivityLog({ tick }: { tick: number }) {
  const [events, setEvents] = useState<AuthEvent[]>([])
  const [next, setNext] = useState(0)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const paged = useRef(false)
  const load = useCallback(async (before?: number) => {
    setLoading(true)
    const r = await accountsApi.events(fetch, before)
    setLoading(false)
    if (!r.ok) {
      setError(r.message)
      return
    }
    setError(null)
    if (before) {
      paged.current = true
      setEvents((old) => [...old, ...r.data.events])
      setNext(r.data.next)
    } else if (paged.current) {
      // A refresh while older pages are open: new events join the top, the pages stay.
      setEvents((old) => withHead(old, r.data.events))
    } else {
      setEvents(r.data.events)
      setNext(r.data.next)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load, tick])
  return (
    <>
      {error && (
        <p role="alert" className="mb-3 text-[0.8125rem] font-semibold text-blaze">
          Could not load the activity: {error}
        </p>
      )}
      <ActivityView events={events} more={next > 0} loading={loading} onMore={() => void load(next)} />
    </>
  )
}

export function AccountsSection({ tick }: { tick: number }) {
  const me = useMe()
  const [version, setVersion] = useState(0)
  const users = useJSON<AccountUser[]>("/api/users", tick + version * 1000003)
  const [pending, setPending] = useState<Pending | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [shown, setShown] = useState<Shown | null>(null)
  const [adding, setAdding] = useState(false)
  const reload = () => setVersion((v) => v + 1)
  const addRef = useRef<HTMLDivElement>(null)
  // Back to the row's menu button once a confirmation closes.
  const focusMenu = (id: string) =>
    requestAnimationFrame(() => {
      const all = Array.from(document.querySelectorAll<HTMLElement>("[data-menu-for]")).filter((e) => e.dataset.menuFor === id)
      ;(all.find((e) => e.offsetParent !== null) ?? all[0])?.focus()
    })

  const run = async (u: AccountUser, a: UserAction) => {
    setBusy(true)
    setError(null)
    let r: { ok: true; data: unknown } | { ok: false; message: string }
    switch (a) {
      case "delete":
        r = await accountsApi.remove(fetch, u.id)
        break
      case "reset": {
        const x = await accountsApi.reset(fetch, u.id)
        if (x.ok && x.data.password) setShown({ username: u.username, password: x.data.password })
        r = x
        break
      }
      case "revoke":
        r = await accountsApi.revoke(fetch, u.id)
        break
      case "make-admin":
        r = await accountsApi.patch(fetch, u.id, { role: "admin" })
        break
      case "make-viewer":
        r = await accountsApi.patch(fetch, u.id, { role: "viewer" })
        break
      case "disable":
        r = await accountsApi.patch(fetch, u.id, { disabled: true })
        break
      case "enable":
        r = await accountsApi.patch(fetch, u.id, { disabled: false })
        break
      default:
        r = await accountsApi.patch(fetch, u.id, { unlock: true })
    }
    setBusy(false)
    setPending(null)
    focusMenu(u.id)
    if (!r.ok) setError(`${ACTION_LABEL[a]} ${u.username}: ${r.message}`)
    reload()
  }

  if (users.signedOut) return <SignInAgain />
  if (users.error)
    return (
      <div role="alert" className="max-w-[60rem] border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load the users</p>
        <p className="mt-1 text-ink-2">{users.error}.</p>
      </div>
    )
  if (!users.data) return <span aria-hidden className="skeleton h-40!" />
  const list = Array.isArray(users.data) ? users.data : []
  return (
    <div className="max-w-[60rem] space-y-8">
      <div>
        <h2 className="text-xl font-bold tracking-[-0.01em]">Accounts</h2>
        <p className="mt-0.5 text-sm text-ink-2">Who can sign in to this Panopticon, and the sign-in log. Environment users are changed in the environment.</p>
      </div>
      <div ref={addRef}>
        <UsersView
          users={list}
          self={me?.name ?? ""}
          pending={pending}
          busy={busy}
          error={error}
          shown={shown}
          onPick={(u, a) => {
            setError(null)
            if (a === "own-account") location.hash = "#/settings/account"
            else if (CONFIRMED.includes(a)) setPending({ id: u.id, action: a })
            else void run(u, a)
          }}
          onConfirm={() => {
            const u = list.find((x) => x.id === pending?.id)
            if (u && pending) void run(u, pending.action)
          }}
          onCancelPending={() => {
            if (pending) focusMenu(pending.id)
            setPending(null)
          }}
          onDismissShown={() => setShown(null)}
          adding={adding}
          onAdd={() => {
            setError(null)
            setAdding(true)
          }}
          add={<AddUserPanel onCancel={() => setAdding(false)} onDone={() => { setAdding(false); reload() }} onCreated={setShown} />}
        />
      </div>
      <ActivityLog tick={tick} />
    </div>
  )
}
