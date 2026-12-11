import { useMemo } from "react"
import { useJSON } from "@/lib/data"
import { StackBlock } from "@/storage-rows"
import { asOfText, stackForItem, storageHash, storageLineText, type StorageHost, type StorageSummary } from "@/lib/storage"

// The map panel's one Storage line: counts and the worst disk of a node that
// reports a layout, linking to its Storage screen. Nothing when the node does
// not report one or the request failed.
export function StorageLine({ node, tick }: { node: string; tick: number }) {
  const list = useJSON<StorageSummary[]>("/api/storage", tick)
  if (list.error) return null
  const s = list.data?.find((x) => x.node === node)
  const text = s ? storageLineText(s) : null
  if (!text) return null
  return (
    <p className="text-[0.8125rem]">
      <a href={storageHash(node)} className="font-mono underline underline-offset-2">
        {text}
      </a>
    </p>
  )
}

const STORAGE_ITEM = /^(disk-|raid-|pool-|fs_)/

// The issue page's Storage panel: the stack a disk, array, pool or
// filesystem issue belongs to, its row marked. Nothing for any other item,
// on an error, for a host that is not reported or an item in no stack.
export function StoragePanel({ node, itemKey, tick }: { node: string; itemKey: string; tick: number }) {
  if (!STORAGE_ITEM.test(itemKey) || !node) return null
  return <LoadedStoragePanel node={node} itemKey={itemKey} tick={tick} />
}

function LoadedStoragePanel({ node, itemKey, tick }: { node: string; itemKey: string; tick: number }) {
  const host = useJSON<StorageHost>(`/api/storage/${encodeURIComponent(node)}`, tick)
  const h = host.data
  const found = h ? stackForItem(h, itemKey) : null
  const now = useMemo(() => new Date(), [host.data])
  if (host.error || !h || !found) return null
  const { stack, marked } = found
  const component = stack.rows.find((r) => r.id === marked)?.component
  return (
    <section aria-labelledby="storage-h" className="border border-rule-strong bg-surface">
      <h2 id="storage-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        Storage
      </h2>
      <p className="px-4 pt-2.5 text-xs text-ink-2">
        <span className="font-mono">{h.name}</span>
        {h.asOf && <span className="ml-2">{asOfText(h.asOf, now)}</span>}
      </p>
      <div className="overflow-x-auto px-1 py-2">
        <table className="w-full border-collapse text-sm">
          <StackBlock host={h} stack={stack} marked={null} markedRow={marked} markedNote=" (this issue)" compact />
        </table>
      </div>
      <p className="px-4 pb-3 text-[0.8125rem]">
        <a href={storageHash(node, component)} className="font-mono underline underline-offset-2">
          Open in Storage
        </a>
      </p>
    </section>
  )
}
