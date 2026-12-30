// The actions of one folder row, and the text that confirms its deletion.

import type { ComponentProps } from "react"
import { Ellipsis, FolderInput, FolderPlus, Pencil, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import type { Folder } from "@/lib/folders"

export function FolderMenu({
  name,
  onRename,
  onNewInside,
  onMove,
  onDelete,
  canNest,
  onCloseAutoFocus,
}: {
  name: string
  onRename: () => void
  onNewInside: () => void
  onMove: () => void
  onDelete: () => void
  canNest: boolean // false at the deepest level
  // Lets the screen keep focus from returning to the trigger, for a rename field.
  onCloseAutoFocus?: ComponentProps<typeof DropdownMenuContent>["onCloseAutoFocus"]
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button type="button" variant="ghost" size="icon" className="size-7" aria-label={`Actions for folder ${name}`}>
          <Ellipsis aria-hidden />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" onCloseAutoFocus={onCloseAutoFocus}>
        <DropdownMenuItem onSelect={onRename}>
          <Pencil aria-hidden />
          Rename
        </DropdownMenuItem>
        {canNest && (
          <DropdownMenuItem onSelect={onNewInside}>
            <FolderPlus aria-hidden />
            New folder inside
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={onMove}>
          <FolderInput aria-hidden />
          Move
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onDelete}>
          <Trash2 aria-hidden />
          Delete
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function deleteFolderText(folder: Folder, folders: Folder[]): string {
  const parent = folders.find((f) => f.id === folder.parentId)
  const moves = parent
    ? `Its folders and items move to "${parent.name}".`
    : "Its folders move to the top level and its items to Not in a folder."
  return `Delete "${folder.name}"? ${moves} A folder with the same name there merges with it.`
}
