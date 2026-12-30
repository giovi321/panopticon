// The dialog that moves items or a folder: the folder tree to pick from, and a
// field that makes a folder inside the picked one. It does no requests itself.

import { useEffect, useRef, useState, type ComponentProps } from "react"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import type { Folder } from "@/lib/folders"
import { folderOptions, levelOf, MAX_DEPTH, moveTargets } from "@/lib/outline"

type Props = {
  open: boolean
  title: string // "Move 3 checks" or "Move Remote access"
  folders: Folder[]
  counts: Record<number, number>
  moving: { kind: "items"; refs: string[] } | { kind: "folder"; id: number }
  busy: boolean
  error: string | null
  onMove: (target: number | null) => void
  onCreate: (parentId: number | null, name: string) => void
  onClose: () => void
}

// The body is mounted only while open, so each opening starts with no choice.
export function MoveDialog(props: Props) {
  return props.open ? <MoveDialogBody {...props} /> : null
}

function Target({ depth, ...props }: ComponentProps<"button"> & { depth: number }) {
  return (
    <button
      type="button"
      className="flex min-h-10 w-full items-center gap-2 rounded-sm pr-2 text-left text-sm hover:bg-sunk disabled:pointer-events-none disabled:text-ink-3 aria-pressed:bg-ink aria-pressed:text-ground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      style={{ paddingLeft: 8 + 24 * depth }}
      {...props}
    />
  )
}

function MoveDialogBody({ title, folders, counts, moving, busy, error, onMove, onCreate, onClose }: Props) {
  const [picked, setPicked] = useState<number | null | undefined>(undefined) // undefined: nothing picked
  const [name, setName] = useState("")
  const [sent, setSent] = useState<"create" | "move">("move") // which button the orb sits beside
  const wasBusy = useRef(busy)

  // The name clears once a create has gone through, and stays after a failed one.
  useEffect(() => {
    if (wasBusy.current && !busy && !error && sent === "create") setName("")
    wasBusy.current = busy
  }, [busy, error, sent])

  const reasons = moving.kind === "folder" ? moveTargets(folders, moving.id) : new Map<number, string | null>()
  // A picked folder that has gone, or can no longer take the move, is no choice.
  const target = typeof picked === "number" && (!folders.some((f) => f.id === picked) || reasons.get(picked)) ? undefined : picked
  const parent = target ?? null
  const parentName = folders.find((f) => f.id === parent)?.name
  const full = parent !== null && levelOf(folders, parent) >= MAX_DEPTH
  const root = moving.kind === "folder" ? "Top level" : "Not in a folder"
  const createLabel = parentName ? `New folder inside ${parentName}` : "New folder at the top level"
  const orb = <ThinkingOrb state="thinking" size={16} label={sent === "move" ? "Moving" : "Creating"} />

  return (
    <Dialog
      open
      onClose={onClose}
      title={title}
      footer={
        <>
          <Button
            type="button"
            size="sm"
            disabled={busy || target === undefined}
            onClick={() => {
              setSent("move")
              onMove(parent)
            }}
          >
            Move
          </Button>
          {busy && sent === "move" && orb}
          {error && (
            <p role="alert" className="w-full text-[0.8125rem] font-semibold text-blaze">
              {error}
            </p>
          )}
        </>
      }
    >
      <div className="w-[26rem] max-w-full px-4 py-3">
        <ul aria-label="Move to">
          {folderOptions(folders).map((o) => {
            const reason = reasons.get(o.value)
            return (
              <li key={o.value}>
                <Target depth={o.depth} aria-pressed={target === o.value} disabled={busy || !!reason} onClick={() => setPicked(o.value)}>
                  <span className="min-w-0 break-words font-semibold">{o.label}</span>
                  {reason && <span className="text-xs">{reason}</span>}
                  <span className="tabular ml-auto font-mono">{counts[o.value] ?? 0}</span>
                </Target>
              </li>
            )
          })}
          <li>
            <Target depth={0} aria-pressed={target === null} disabled={busy} onClick={() => setPicked(null)}>
              {root}
            </Target>
          </li>
        </ul>
        <form
          className="mt-3 flex items-center gap-2 border-t border-rule pt-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (!name.trim() || busy || full) return
            setSent("create")
            onCreate(parent, name.trim())
          }}
        >
          <Input
            mono={false}
            className="h-8 min-w-0 flex-1"
            aria-label={createLabel}
            placeholder={createLabel}
            disabled={full}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <Button type="submit" variant="outline" size="sm" disabled={busy || full || !name.trim()}>
            Create
          </Button>
          {busy && sent === "create" && orb}
        </form>
        {full && <p className="mt-1 text-xs text-ink-3">Folders nest {MAX_DEPTH} levels at most</p>}
      </div>
    </Dialog>
  )
}
