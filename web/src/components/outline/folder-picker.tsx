// The Folder field of an editor: the folder tree in a select.

import { Select } from "@/components/ui/input"
import type { Folder } from "@/lib/folders"
import { folderOptions } from "@/lib/outline"

export function FolderPicker({
  id,
  folders,
  value,
  onChange,
  disabled,
}: {
  id: string
  folders: Folder[]
  value: number | null
  onChange: (v: number | null) => void
  disabled?: boolean
}) {
  return (
    <Select id={id} value={value ?? ""} disabled={disabled} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
      <option value="">Not in a folder</option>
      {folderOptions(folders).map((o) => (
        <option key={o.value} value={o.value}>
          {"\u00a0\u00a0".repeat(o.depth) + o.label}
        </option>
      ))}
    </Select>
  )
}
