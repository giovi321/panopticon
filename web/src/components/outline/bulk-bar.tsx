// The bar over the outline while items are ticked.

import { Button } from "@/components/ui/button"

export function BulkBar({ count, onMove, onClear }: { count: number; onMove: () => void; onClear: () => void }) {
  return (
    <div role="group" aria-label="Selected items" className="flex min-h-10 flex-wrap items-center gap-2 rounded-sm border border-rule-strong bg-surface px-3 py-1">
      <span className="tabular mr-2 text-sm font-semibold">{`${count} selected`}</span>
      <Button type="button" size="sm" onClick={onMove}>
        Move to folder
      </Button>
      <Button type="button" variant="ghost" size="sm" onClick={onClear}>
        Clear selection
      </Button>
    </div>
  )
}
