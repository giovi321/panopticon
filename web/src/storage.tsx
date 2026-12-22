import { useEffect, useMemo, useRef, useState } from "react"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import type { Disk } from "@/lib/disks"
import type { RetiredDisk } from "@/lib/disk-retire"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { VerdictsContext } from "@/smart-drive"
import { NO_PHYSICAL_TEXT, columnsOf, filterHosts, filterPhysical, hashWantsSmart, needle, parseStorageHash, readPhysicalOnly, writePhysicalOnly, type StorageHost } from "@/lib/storage"
import { ColumnChooser, useColumnLayout, useColumnPrefs } from "@/storage-columns"
import { HostSheet, PhysicalSheet } from "@/storage-rows"

const MAIN = "mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8"

// useHash re-renders when the hash changes and gives the node and component
// in #/storage/<node>/<component>.
function useHash() {
  const [hash, setHash] = useState(() => location.hash)
  useEffect(() => {
    const on = () => setHash(location.hash)
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  return { hash, ...parseStorageHash(hash) }
}

export function StorageScreen({ tick }: { tick: number }) {
  const storage = useJSON<StorageHost[]>("/api/storage?detail=1", tick)
  const disksData = useJSON<Disk[]>("/api/disks", tick)
  const retiredData = useJSON<RetiredDisk[]>("/api/disks/retired", tick)
  const { hash, node, component } = useHash()
  const [physical, setPhysical] = useState(readPhysicalOnly)
  const [query, setQuery] = useState("")
  const layout = useColumnLayout()
  const cols = useColumnPrefs()
  const applied = useRef<string | null>(null)
  const [closed, setClosed] = useState<Set<string>>(() => new Set())
  const now = useMemo(() => new Date(), [storage.data])

  const hosts = storage.data
  const disks = disksData.data
  const verdicts = useMemo(() => new Map((disks ?? []).flatMap((d) => (d.verdict ? [[d.id, d.verdict] as [string, string]] : []))), [disks])
  // A link to a drive's SMART block opens the physical drives list, once per
  // link: the switch stays the owner's choice afterwards.
  useEffect(() => {
    if (hashWantsSmart(hash)) setPhysical(true)
  }, [hash])
  const shown = useMemo(() => (hosts ? filterHosts(hosts, query) : []), [hosts, query])
  const shownPhysical = useMemo(() => (hosts && physical ? filterPhysical(hosts, disks ?? [], query) : []), [hosts, disks, query, physical])
  const visible = physical ? shownPhysical.map((e) => e.host) : shown
  const unknownNode = hosts !== null && node !== null && !hosts.some((h) => h.node === node)

  // Open and scroll to the host in the hash once per hash, as soon as its
  // section exists (the filter may hide it for a while). The route listener
  // scrolls to the top on every hash change, so scroll after it.
  useEffect(() => {
    applied.current = null
  }, [hash])
  useEffect(() => {
    if (!hosts || node === null || applied.current === hash) return
    if (!visible.some((h) => h.node === node)) return
    const t = window.setTimeout(() => {
      const el = document.getElementById(`storage-${node}`)
      if (!el) return
      applied.current = hash
      setClosed((c) => {
        if (!c.has(node)) return c
        const n = new Set(c)
        n.delete(node)
        return n
      })
      el.scrollIntoView({ block: "start" })
    }, 0)
    return () => window.clearTimeout(t)
  }, [hosts, node, hash, visible])

  if (storage.signedOut)
    return (
      <main className={MAIN}>
        <h1 className="sr-only">Storage</h1>
        <SignInAgain />
      </main>
    )
  if (storage.error && !hosts)
    return (
      <main className={MAIN}>
        <h1 className="sr-only">Storage</h1>
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the storage layout</p>
          <p className="mt-1 text-ink-2">{storage.error}. This page retries every 30 s.</p>
        </div>
      </main>
    )
  if (!hosts)
    return (
      <main aria-busy="true" className={MAIN}>
        <h1 className="sr-only">Storage</h1>
        <div aria-hidden className="space-y-2">
          <span className="skeleton h-9!" />
          <span className="skeleton h-14!" />
          <span className="skeleton h-14!" />
        </div>
      </main>
    )

  const parentName = (h: StorageHost) => hosts.find((p) => p.node === h.parent)?.name ?? h.parent

  return (
    <VerdictsContext.Provider value={verdicts}>
    <main className={MAIN}>
      <h1 className="sr-only">Storage</h1>
      {unknownNode && (
        <p role="status" className="mb-3 border border-rule-strong bg-surface px-3 py-2 text-sm">
          {node} reports no storage layout
        </p>
      )}
      <div className="mb-4 flex flex-wrap items-center gap-x-5 gap-y-1">
        <Input
          type="search"
          aria-label="Find a device"
          value={query}
          onChange={(ev) => setQuery(ev.target.value)}
          onKeyDown={(ev) => {
            if (ev.key === "Escape" && query !== "") {
              ev.preventDefault()
              setQuery("")
            }
          }}
          placeholder="Find a device, serial or mount point"
          autoComplete="off"
          className="max-w-[32rem] flex-1 basis-64"
        />
        <label htmlFor="storage-physical" className="flex cursor-pointer items-center text-[0.8125rem]">
          <Switch
            id="storage-physical"
            checked={physical}
            onCheckedChange={(v) => {
              setPhysical(v)
              writePhysicalOnly(v)
            }}
          />
          <span className="ml-1">Physical drives only</span>
        </label>
        {physical && (
          <ColumnChooser layout={layout} prefs={cols.prefs} onChange={cols.save} onReset={() => cols.reset(layout)} failed={cols.failed} />
        )}
      </div>
      {hosts.length === 0 ? (
        <p className="text-sm text-ink-2">No host reports a storage layout yet</p>
      ) : visible.length === 0 ? (
        <p role="status" className="text-sm text-ink-2">
          {physical && needle(query) === "" ? NO_PHYSICAL_TEXT : `No device matches ${needle(query)}`}
        </p>
      ) : (
        <div className="space-y-3">
          {physical
            ? shownPhysical.map(({ host: h, view }) => (
                <PhysicalSheet
                  key={h.node}
                  host={h}
                  view={view}
                  columns={columnsOf(cols.prefs[layout])}
                  onOpenStack={(n, comp) => {
                    setPhysical(false)
                    writePhysicalOnly(false)
                    location.hash = `#/storage/${encodeURIComponent(n)}/${encodeURIComponent(comp)}`
                  }}
                  open={needle(query) !== "" || !closed.has(h.node)}
                  onToggle={() =>
                    needle(query) === "" &&
                    setClosed((c) => {
                      const n = new Set(c)
                      if (n.has(h.node)) n.delete(h.node)
                      else n.add(h.node)
                      return n
                    })
                  }
                  query={query}
                  indent={!!h.parent}
                  now={now}
                  parentName={h.parent ? parentName(h) : undefined}
                  openComponent={node === h.node ? component : null}
                  retired={(retiredData.data ?? []).filter((r) => r.node === h.node)}
                  tick={tick}
                />
              ))
            : shown.map((h) => (
            <HostSheet
              key={h.node}
              host={h}
              open={needle(query) !== "" || !closed.has(h.node)}
              onToggle={() =>
                needle(query) === "" &&
                setClosed((c) => {
                  const n = new Set(c)
                  if (n.has(h.node)) n.delete(h.node)
                  else n.add(h.node)
                  return n
                })
              }
              marked={node === h.node ? component : null}
              query={query}
              indent={!!h.parent}
              now={now}
              parentName={h.parent ? parentName(h) : undefined}
              tick={tick}
            />
          ))}
        </div>
      )}
    </main>
    </VerdictsContext.Provider>
  )
}
