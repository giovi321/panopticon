import { describe, expect, it } from "vitest"
import type { Disk } from "./disks"
import {
  asOfText,
  bytes,
  emptyText,
  diskMatchesQuery,
  filterHosts,
  rowMatchesQuery,
  folds,
  deviceCount,
  foldsWithMark,
  knownNode,
  hostSentence,
  lastFullText,
  membersLine,
  notReportedText,
  mountSlug,
  parseStorageHash,
  stackForItem,
  storageHash,
  storageLineText,
  typeWord,
  isVirtualModel,
  physicalView,
  filterPhysical,
  NO_PHYSICAL_TEXT,
  DEFAULT_COLUMNS,
  PHYSICAL_COLUMNS,
  readColumnPrefs,
  chooserOrder,
  toggleColumn,
  moveColumn,
  columnsOf,
  driveChipsText,
  type StorageHost,
  type StorageRow,
  type StorageStack,
} from "./storage"

const row = (r: Partial<StorageRow> & { id: string; label: string }): StorageRow => ({
  type: "part",
  depth: 0,
  ...r,
})
const stack = (id: string, kind: string, attention: boolean, rows: StorageRow[], components: string[] = [], mounts: string[] = []): StorageStack => ({
  id,
  kind,
  attention,
  components,
  mounts,
  rows,
})

const tank = stack(
  "tank",
  "zpool",
  true,
  [
    row({ id: "tank", label: "tank", type: "zpool", state: "DEGRADED", stateLevel: "warning" }),
    row({ id: "t-m", label: "mirror-0", type: "vdev", depth: 1 }),
    row({ id: "t-a", label: "sda", type: "disk", depth: 2, component: "disk-ser0003", disk: "Disk sda", score: 55, scoreLevel: "warning" }),
    row({ id: "t-b", label: "sdb", type: "disk", depth: 2, component: "disk-ser0004", score: 90 }),
    row({ id: "t-d", label: "tank/media", type: "dataset", depth: 1, mount: "/tank/media" }),
  ],
  ["pool-tank", "disk-ser0003", "disk-ser0004"],
  ["fs-tank-media"],
)
const md0 = stack("md0", "md", false, [
  row({ id: "md0", label: "md0", type: "raid1", state: "2/2 active" }),
  row({ id: "m-a", label: "sdc1", depth: 1, score: 99 }),
  row({ id: "m-b", label: "sdd1", depth: 1, score: 98 }),
])
const rpool = stack("rpool", "zpool", false, [
  row({ id: "rpool", label: "rpool", type: "zpool", state: "ONLINE" }),
  row({ id: "r-m", label: "mirror-0", type: "vdev", depth: 1 }),
  row({ id: "r-a", label: "nvme0n1p3", depth: 2, score: 95 }),
  row({ id: "r-b", label: "nvme1n1p3", depth: 2, score: 97 }),
  row({ id: "r-d", label: "rpool/data/subvol-105-disk-0", type: "dataset", depth: 1, mount: "/rpool/data/subvol-105-disk-0" }),
])
const logsPool = stack("lp", "zpool", false, [
  row({ id: "lp", label: "lp", type: "zpool" }),
  row({ id: "lp-m", label: "mirror-0", type: "vdev", depth: 1 }),
  row({ id: "lp-a", label: "sdf", depth: 2, score: 90 }),
  row({ id: "lp-l", label: "logs", type: "vdev", depth: 1 }),
  row({ id: "lp-b", label: "nvme2n1", depth: 2, score: 88 }),
])
const sde = stack("sde", "disk", false, [row({ id: "sde", label: "sde", type: "disk", score: 92, component: "disk-ser0009" })])

const host = (over: Partial<StorageHost> & { node: string; name: string }): StorageHost => ({
  kind: "host",
  state: "ok",
  reported: true,
  complete: true,
  diskCount: 0,
  stackCount: 0,
  mountCount: 0,
  attention: 0,
  stacks: [],
  guests: [],
  servedTo: [],
  ...over,
})

const host1 = host({
  node: "host1",
  name: "host1",
  diskCount: 6,
  stackCount: 4,
  mountCount: 9,
  stacks: [
    {
      ...tank,
      rows: tank.rows.map((r) => (r.id === "t-d" ? { ...r, links: [{ node: "vm1", text: "mounted by vm1 at /mnt/media (nfs4)" }] } : r)),
    },
    md0,
    rpool,
    sde,
  ],
})
const vm1 = host({
  node: "vm1",
  name: "vm1",
  kind: "vm",
  parent: "host1",
  stacks: [stack("vda", "disk", false, [row({ id: "vda", label: "vda", type: "disk" }), row({ id: "vm-m", label: "media", type: "fs", depth: 1, mount: "/mnt/media" })])],
})
const hosts = [host1, vm1]

describe("words and sizes", () => {
  it("typeWord", () => {
    expect(typeWord("zpool")).toBe("zfs pool")
    expect(typeWord("part")).toBe("partition")
    expect(typeWord("raid1")).toBe("raid1")
    expect(typeWord("weird")).toBe("weird")
  })
  it("bytes", () => {
    expect(bytes(2000398934016)).toBe("2.0 TB")
    expect(bytes(8001563222016)).toBe("8.0 TB")
    expect(bytes(7300000000000)).toBe("7.3 TB")
    expect(bytes(34359738368)).toBe("34 GB")
    expect(bytes(120034123776)).toBe("120 GB")
    expect(bytes(512_000_000)).toBe("512 MB")
    expect(bytes(9_996_000_000_000)).toBe("10 TB")
    expect(bytes(999_960_000)).toBe("1.0 GB")
    expect(bytes(undefined)).toBe("")
  })
})

describe("folding", () => {
  it("folds healthy stacks only on hosts with more than three stacks", () => {
    expect(folds(host1, rpool)).toBe(true)
    expect(folds(host1, tank)).toBe(false)
    const three = host({ node: "h", name: "h", stacks: [md0, rpool, sde] })
    expect(three.stacks.every((s) => !folds(three, s))).toBe(true)
  })
  it("a stack holding the marked row never folds", () => {
    const marked = { ...rpool, rows: rpool.rows.map((r) => (r.id === "r-a" ? { ...r, component: "disk-x" } : r)) }
    expect(foldsWithMark(host1, marked, null)).toBe(true)
    expect(foldsWithMark(host1, marked, "other")).toBe(true)
    expect(foldsWithMark(host1, marked, "disk-x")).toBe(false)
  })
  it("a stack holding the marked row id never folds", () => {
    expect(foldsWithMark(host1, rpool, null, "", "r-a")).toBe(false)
    expect(foldsWithMark(host1, rpool, null, "", "nope")).toBe(true)
    expect(foldsWithMark(host1, rpool, "other", "", null)).toBe(true)
  })
  it("membersLine", () => {
    expect(membersLine(rpool)).toBe("mirror-0 · nvme0n1p3 95 · nvme1n1p3 97")
    expect(membersLine(logsPool)).toBe("mirror-0 · sdf 90 · logs · nvme2n1 88")
    expect(membersLine(md0)).toBe("sdc1 99 · sdd1 98")
  })
})

describe("filter", () => {
  it("matches a disk serial through the component", () => {
    const r = filterHosts(hosts, "ser0003")
    expect(r.map((h) => h.node)).toEqual(["host1"])
    expect(r[0].stacks.map((s) => s.id)).toEqual(["tank"])
  })
  it("keeps the parent of a guest whose hypervisor is filtered out", () => {
    const r = filterHosts(hosts, "/mnt/media")
    expect(r.map((h) => h.node)).toEqual(["vm1"])
    expect(r[0].parent).toBe("host1")
  })
  it("is case-insensitive and matches the host name with all stacks", () => {
    expect(filterHosts(hosts, "SER0003")).toHaveLength(1)
    const r = filterHosts(hosts, "HOST1")
    expect(r[0].stacks).toHaveLength(4)
  })
  it("matches the disks of a host that does not report", () => {
    const h = host({ node: "h3", name: "h3", reported: false, disks: [{ name: "sda", serial: "ZX9", model: "Acme 4000" } as never] })
    expect(filterHosts([h], "zx9")).toEqual([h])
    expect(filterHosts([h], "acme")).toEqual([h])
    expect(filterHosts([h], "sda")).toEqual([h])
    expect(filterHosts([h], "nope")).toEqual([])
  })
  it("marks only the rows that match, case-insensitively", () => {
    const rows = tank.rows
    expect(rows.filter((r) => rowMatchesQuery(r, "SER0003")).map((r) => r.id)).toEqual(["t-a"])
    expect(rows.filter((r) => rowMatchesQuery(r, "/tank/media")).map((r) => r.id)).toEqual(["t-d"])
    expect(rows.filter((r) => rowMatchesQuery(r, "  "))).toEqual([])
  })
  it("does not search the link text of a non-mount row", () => {
    const d = row({ id: "d", label: "x", type: "dataset", links: [{ node: "vm1", text: "mounted by vm1 at /mnt/media" }] })
    expect(rowMatchesQuery(d, "/mnt/media")).toBe(false)
  })
  it("no fold while a query is set", () => {
    expect(foldsWithMark(host1, rpool, null, "")).toBe(true)
    expect(foldsWithMark(host1, rpool, null, "x")).toBe(false)
  })
  it("marks a disk of a host that does not report", () => {
    expect(diskMatchesQuery({ name: "sda", serial: "ZX9" }, "zx9")).toBe(true)
    expect(diskMatchesQuery({ name: "sda" }, "")).toBe(false)
  })
  it("matches the link text of a row", () => {
    const r = row({ id: "n", label: "/mnt/media", type: "mount", mount: "/mnt/media", links: [{ node: "host1", text: "host1:/tank/media" }] })
    expect(rowMatchesQuery(r, "/TANK/media")).toBe(true)
    expect(rowMatchesQuery(r, "/tank/other")).toBe(false)
  })
  it("returns nothing for no match and the list for an empty query", () => {
    expect(filterHosts(hosts, "nothing-like-this")).toEqual([])
    expect(filterHosts(hosts, "")).toBe(hosts)
  })
})

describe("sentences", () => {
  it("hostSentence", () => {
    expect(hostSentence(host1)).toBe("6 disks · 4 stacks · 9 mounts")
    expect(hostSentence({ ...host1, diskCount: 1, stackCount: 1, mountCount: 1 })).toBe("1 disk · 1 stack · 1 mount")
  })
  it("notReportedText", () => {
    expect(notReportedText(host({ node: "host3", name: "host3", reported: false }))).toBe(
      "host3's agent does not report its storage layout; it needs server-status v1.5 or later",
    )
  })
  it("emptyText", () => {
    expect(emptyText(host({ node: "c", name: "c" }))).toBe("No block devices reported")
    expect(emptyText(host({ node: "c", name: "c", reported: false }))).toBe("")
    expect(emptyText(host1)).toBe("")
  })
  it("asOfText and lastFullText", () => {
    const now = new Date(2026, 11, 10, 22, 0)
    const same = new Date(2026, 11, 10, 21, 4).toISOString()
    const older = new Date(2026, 11, 6, 21, 4).toISOString()
    expect(asOfText(same, now)).toBe("as of 21:04")
    expect(asOfText(older, now)).toBe("as of 6 Dec, 21:04")
    expect(asOfText(undefined, now)).toBe("")
    expect(lastFullText(older)).toBe("Showing the last full report from 6 Dec, 21:04")
  })
})

describe("hash", () => {
  it("builds and parses", () => {
    expect(storageHash("host1", "disk-ser0003")).toBe("#/storage/host1/disk-ser0003")
    expect(storageHash("host1")).toBe("#/storage/host1")
    expect(parseStorageHash("#/storage/host1")).toEqual({ node: "host1", component: null })
    expect(parseStorageHash("#/storage/host1/disk-ser0003")).toEqual({ node: "host1", component: "disk-ser0003" })
    expect(parseStorageHash("#/storage")).toEqual({ node: null, component: null })
    expect(parseStorageHash("#/map")).toEqual({ node: null, component: null })
    expect(parseStorageHash("#/storage/a%2Fb")).toEqual({ node: "a/b", component: null })
    expect(parseStorageHash(storageHash("a/b", "c d"))).toEqual({ node: "a/b", component: "c d" })
  })
})

describe("storage card helpers", () => {
  const row = (id: string, ref?: boolean) => ({ id, label: id, type: "disk", depth: 0, ref }) as StorageRow
  const host = (reported: boolean, rows: StorageRow[][]) =>
    ({ reported, stacks: rows.map((r, i) => ({ id: `s${i}`, kind: "disk", attention: false, components: [], mounts: [], rows: r })) }) as unknown as StorageHost

  it("counts devices without reference rows", () => {
    expect(deviceCount(host(true, [[row("a"), row("b")], [row("c"), row("d", true)]]))).toBe(3)
  })
  it("has no count for a host that does not report", () => {
    expect(deviceCount(host(false, []))).toBeUndefined()
  })
  it("knows a node only once the list says so", () => {
    expect(knownNode(null, "x")).toBe(true)
    expect(knownNode([{ node: "a" }], "x")).toBe(false)
    expect(knownNode([{ node: "x" }], "x")).toBe(true)
  })
})

describe("storage links", () => {
  it("mountSlug follows the agent InstanceSlug", () => {
    expect(mountSlug("/")).toBe("root")
    expect(mountSlug("/tank/media")).toBe("tank-media")
    expect(mountSlug("/mnt/Backup Disk")).toBe("mnt-backup-disk")
    expect(mountSlug("/root")).toBe("root")
    expect(mountSlug("///")).toBe("root")
    expect(mountSlug("/\u0130stanbul")).toBe("istanbul")
  })

  it("storageLineText counts with singular words, drops a missing score and is null without a layout or disks", () => {
    expect(storageLineText({ ...host1, reported: true, diskCount: 6, stackCount: 4, worstScore: 23 })).toBe("Storage: 6 disks, 4 stacks, worst disk 23")
    expect(storageLineText({ ...host1, diskCount: 1, stackCount: 1, worstScore: undefined })).toBe("Storage: 1 disk, 1 stack")
    expect(storageLineText({ ...host1, diskCount: 0, virtualDiskCount: 1, stackCount: 1, worstScore: undefined })).toBe("Storage: 1 virtual disk, 1 stack")
    expect(storageLineText({ ...host1, reported: false })).toBeNull()
    expect(storageLineText({ ...host1, reported: true, diskCount: 0, stackCount: 0 })).toBeNull()
  })

  // Row ids as the server sends them: the header row id is the device id.
  const zt = stack(
    "zfs:tank",
    "zpool",
    false,
    [
      row({ id: "zfs:tank", label: "tank", type: "zpool" }),
      row({ id: "zfs:tank/mirror-0", label: "mirror-0", type: "vdev", depth: 1 }),
      row({ id: "sdd1", label: "sdd1", depth: 2, component: "disk-ser0004" }),
    ],
    ["pool-tank", "pool-tank/mirror-0", "disk-ser0004"],
  )
  const mdx = stack("md0", "md", false, [row({ id: "md0", label: "md0", type: "raid1" }), row({ id: "sdc1", label: "sdc1", depth: 1 })], ["raid-md0"])
  const rootStack = stack(
    "sda",
    "disk",
    false,
    [row({ id: "sda", label: "sda", type: "disk", component: "disk-ser0001" }), row({ id: "sda1", label: "sda1", depth: 1, mount: "/" })],
    ["disk-ser0001"],
    ["root"],
  )
  const rootDir = stack(
    "sdb",
    "disk",
    false,
    [row({ id: "sdb", label: "sdb", type: "disk", component: "disk-ser0002" }), row({ id: "mount:sdb1:/root", label: "/root", type: "mount", mount: "/root" })],
    ["disk-ser0002"],
    ["root"],
  )
  const h = host({ node: "h", name: "h", stacks: [rootDir, zt, mdx, rootStack] })

  it("stackForItem resolves disk, raid and pool items", () => {
    expect(stackForItem(h, "disk-ser0004/disk_health_score")).toEqual({ stack: zt, marked: "sdd1" })
    expect(stackForItem(h, "raid-md0/raid_degraded")).toEqual({ stack: mdx, marked: "md0" })
    expect(stackForItem(h, "raid-md0/array_member_left")).toEqual({ stack: mdx, marked: "md0" })
    expect(stackForItem(h, "pool-tank/mirror-0/array_member_left")).toEqual({ stack: zt, marked: "zfs:tank" })
  })

  it("stackForItem picks the stack by the issue kind for a disk in two stacks", () => {
    const shared = stack("md1", "md", false, [row({ id: "md1", label: "md1", type: "raid1" }), row({ id: "sda1", label: "sda1", depth: 1, component: "disk-two" })], ["raid-md1", "disk-two"])
    const pool = stack("zfs:p", "zpool", false, [row({ id: "zfs:p", label: "p", type: "zpool" }), row({ id: "sda2", label: "sda2", depth: 1, component: "disk-two" })], ["pool-p", "disk-two"])
    const two = host({ node: "h", name: "h", stacks: [shared, pool] })
    expect(stackForItem(two, "disk-two/zfs_device_errors")).toEqual({ stack: pool, marked: "sda2" })
    expect(stackForItem(two, "disk-two/md_member_faulty")).toEqual({ stack: shared, marked: "sda1" })
    expect(stackForItem(two, "disk-two/disk_health_score")).toEqual({ stack: shared, marked: "sda1" })
  })

  it("stackForItem prefers / on a slug collision", () => {
    expect(stackForItem(h, "fs_usage/root")).toEqual({ stack: rootStack, marked: "sda1" })
    const only = host({ node: "h", name: "h", stacks: [rootDir] })
    expect(stackForItem(only, "fs_usage/root")).toEqual({ stack: rootDir, marked: "mount:sdb1:/root" })
  })

  it("stackForItem returns null on a slug collision without a / owner", () => {
    const a = stack("sde", "disk", false, [row({ id: "sde", label: "sde", type: "disk" }), row({ id: "sde1", label: "sde1", depth: 1, mount: "/tank/a" })], [], ["tank-a"])
    const b = stack("sdf", "disk", false, [row({ id: "sdf", label: "sdf", type: "disk" }), row({ id: "sdf1", label: "sdf1", depth: 1, mount: "/tank-a" })], [], ["tank-a"])
    expect(stackForItem(host({ node: "h", name: "h", stacks: [a, b] }), "fs_usage/tank-a")).toBeNull()
    expect(stackForItem(host({ node: "h", name: "h", stacks: [a] }), "fs_usage/tank-a")).toEqual({ stack: a, marked: "sde1" })
  })

  it("stackForItem returns null for unknown or non-storage items", () => {
    expect(stackForItem(h, "cpu_usage")).toBeNull()
    expect(stackForItem(h, "disk-nope/x")).toBeNull()
    expect(stackForItem(h, "fs_usage/nope")).toBeNull()
    expect(stackForItem(host({ node: "h", name: "h", reported: false }), "disk-ser0004/x")).toBeNull()
  })
})

// Physical drives: what the "Physical drives only" switch lists.
const disk = (host: string, id: string, over: Partial<Disk> = {}): Disk => ({
  id,
  host,
  hostName: host,
  hostState: "ok",
  name: `Disk ${id}`,
  model: "",
  serial: "",
  rotation: "",
  ssd: false,
  score: 100,
  reasons: [],
  failed: false,
  temperature: null,
  powerOnHours: null,
  wearPercent: null,
  spare: null,
  capacityBytes: null,
  selfTest: null,
  scoreItem: "",
  ...over,
})
const diskRow = (id: string, over: Partial<StorageRow> = {}): StorageRow => row({ id, label: id, type: "disk", ...over })
const memberRow = (id: string, comp: string, over: Partial<StorageRow> = {}): StorageRow => row({ id, label: id, type: "part", depth: 1, component: comp, ...over })

describe("isVirtualModel", () => {
  it("knows the hypervisor models", () => {
    for (const m of ["QEMU HARDDISK", "QEMU DVD-ROM", "VBOX HARDDISK", "VMware Virtual S", "VMware Virtual disk", "Msft Virtual Disk", "Virtual disk", "Red Hat VirtIO", "Google PersistentDisk", "Amazon Elastic Block Store"])
      expect(isVirtualModel(m), m).toBe(true)
    for (const m of ["WDC WD40EFRX-68N32N0", "Samsung SSD 980 PRO 1TB", "ST8000VN004-2M2101", "Amazon EC2 NVMe Instance Storage", "", undefined])
      expect(isVirtualModel(m), String(m)).toBe(false)
  })
})

describe("physicalView", () => {
  it("keeps the SATA and NVMe disks of a bare-metal host", () => {
    const h = host({
      node: "bm",
      name: "bm",
      stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-ser-a", size: 4e12, score: 98 })]), stack("nvme0n1", "disk", false, [diskRow("nvme0n1", { component: "disk-ser-n" })])],
    })
    const v = physicalView(h, [disk("bm", "disk-ser-a", { model: "WDC WD40EFRX", serial: "SER-A", temperature: 31, score: 98 }), disk("bm", "disk-ser-n", { model: "Samsung SSD 980 PRO", serial: "SER-N", ssd: true })])
    expect(v.virtual).toBe(0)
    expect(v.drives.map((d) => [d.kname, d.model, d.serial])).toEqual([
      ["sda", "WDC WD40EFRX", "SER-A"],
      ["nvme0n1", "Samsung SSD 980 PRO", "SER-N"],
    ])
    expect(v.drives[0]).toMatchObject({ size: 4e12, score: 98, temperature: 31 })
  })

  it("drops a VM's QEMU HARDDISK", () => {
    const h = host({ node: "vm", name: "vm", kind: "vm", stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-q1", size: 32e9 })])] })
    const v = physicalView(h, [disk("vm", "disk-q1", { model: "QEMU HARDDISK", serial: "drive-scsi0" })])
    expect(v.drives).toEqual([])
    expect(v.virtual).toBe(1)
  })

  it("drops a disk the server marks virtual, whatever its model", () => {
    const h = host({ node: "vm", name: "vm", kind: "vm", stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-v1", size: 32e9 })])] })
    const v = physicalView(h, [{ id: "disk-v1", host: "vm", hostName: "vm", hostState: "ok", name: "Disk sda", model: "Cloud disk", serial: "SER0001", ssd: true, capacityBytes: 32e9, virtual: true }])
    expect(v.drives).toEqual([])
    expect(v.virtual).toBe(1)
  })

  it("drops a VM's virtio disk that has no serial, with or without SMART items", () => {
    const h = host({ node: "vm", name: "vm", kind: "vm", stacks: [stack("vda", "disk", false, [diskRow("vda"), memberRow("vda1", "")])] })
    const v = physicalView(h, [])
    expect(v.drives).toEqual([])
    expect(v.virtual).toBe(1)
    // a vd* name with no serial is virtual on any host kind
    const bm = host({ node: "bm", name: "bm", stacks: [stack("xvda", "disk", false, [diskRow("xvda", { component: "disk-x" })])] })
    expect(physicalView(bm, [disk("bm", "disk-x")]).drives).toEqual([])
  })

  it("drops zvols, volumes and partitions: only disk rows count", () => {
    const h = host({
      node: "bm",
      name: "bm",
      stacks: [stack("tank", "zpool", false, [row({ id: "tank", label: "tank", type: "zpool" }), row({ id: "z", label: "zd0", type: "zvol", depth: 1 }), row({ id: "l", label: "lv0", type: "lvm", depth: 1 })])],
    })
    expect(physicalView(h, [])).toEqual({ drives: [], virtual: 0 })
  })

  it("shows a passed-through disk under the VM only", () => {
    const hv = host({
      node: "hv",
      name: "hv",
      stacks: [stack("sde", "disk", false, [diskRow("sde", { component: "disk-pn", ref: true, links: [{ node: "vm", text: "passed through to vm (102)" }] })])],
    })
    const vm = host({
      node: "vm",
      name: "vm",
      kind: "vm",
      parent: "hv",
      stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-pn", links: [{ node: "hv", text: "passed through from HV" }] }), memberRow("sda1", "disk-pn")])],
    })
    const d = [disk("vm", "disk-pn", { model: "ST2000DM001", serial: "PN2234P", holds: "/srv/data" }), disk("hv", "disk-pn", { model: "ST2000DM001", serial: "PN2234P" })]
    expect(physicalView(hv, d).drives).toEqual([])
    const v = physicalView(vm, d)
    expect(v.drives).toHaveLength(1)
    expect(v.drives[0]).toMatchObject({ kname: "sda", serial: "PN2234P", holds: "/srv/data", passedFrom: "HV" })
  })

  it("keeps a passed-through disk even when it has no serial or model of its own", () => {
    const vm = host({ node: "vm", name: "vm", kind: "vm", stacks: [stack("vdb", "disk", false, [diskRow("vdb", { links: [{ node: "hv", text: "passed through from HV" }] })])] })
    expect(physicalView(vm, []).drives).toHaveLength(1)
  })

  it("lists each member disk of an md array once", () => {
    const h = host({
      node: "bm",
      name: "bm",
      stacks: [
        stack("md0", "md", false, [row({ id: "md0", label: "md0", type: "raid1" }), memberRow("sda1", "disk-a", { disk: "Disk sda" }), memberRow("sdb1", "disk-b", { disk: "Disk sdb" })]),
        stack("md1", "md", false, [row({ id: "md1", label: "md1", type: "raid1" }), memberRow("sda2", "disk-a", { disk: "Disk sda" }), memberRow("sdb2", "disk-b", { disk: "Disk sdb" })]),
      ],
    })
    const v = physicalView(h, [disk("bm", "disk-a", { model: "WDC A", serial: "A", holds: "md0 raid1 /" }), disk("bm", "disk-b", { model: "WDC B", serial: "B", holds: "md0 raid1 /" })])
    expect(v.drives.map((d) => d.kname)).toEqual(["sda", "sdb"])
    expect(v.drives[0].holds).toBe("md0 raid1 /")
  })

  it("lists a SMART-only disk the layout lacks, once", () => {
    const h = host({ node: "bm", name: "bm", stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-a" })])] })
    const v = physicalView(h, [disk("bm", "disk-a", { name: "Disk sda", model: "WDC A", serial: "A" }), disk("bm", "disk-x", { name: "Disk sdx", model: "ST8000", serial: "X" }), disk("bm", "disk-q", { name: "Disk sdq", model: "QEMU HARDDISK" })])
    expect(v.drives.map((d) => d.kname)).toEqual(["sda", "sdx"])
    expect(v.virtual).toBe(1)
  })

  it("lists the disks of a host that does not report a layout", () => {
    const h = host({ node: "old", name: "old", reported: false, disks: [disk("old", "disk-s", { name: "Disk sda", model: "Samsung SSD 870", serial: "S", score: 55 }), disk("old", "disk-q", { name: "Disk sdb", model: "QEMU HARDDISK" })] })
    const v = physicalView(h, [])
    expect(v.drives.map((d) => d.kname)).toEqual(["sda"])
    expect(v.drives[0]).toMatchObject({ score: 55, level: "warning" })
    expect(v.virtual).toBe(1)
  })
})

describe("filterPhysical", () => {
  const bm = host({ node: "bm", name: "bm", stacks: [stack("sda", "disk", false, [diskRow("sda", { component: "disk-a" })]), stack("sdb", "disk", false, [diskRow("sdb", { component: "disk-b" })])] })
  const vm = host({ node: "vm", name: "vm", kind: "vm", stacks: [stack("vda", "disk", false, [diskRow("vda")])] })
  const disks = [disk("bm", "disk-a", { model: "WDC A", serial: "SERIAL-A" }), disk("bm", "disk-b", { model: "WDC B", serial: "SERIAL-B", holds: "md0 raid1 /" })]
  it("lists only machines with a physical drive, with or without a query", () => {
    expect(filterPhysical([bm, vm], disks, "").map((e) => e.host.node)).toEqual(["bm"])
    expect(filterPhysical([vm], disks, "")).toEqual([])
    expect(NO_PHYSICAL_TEXT).toBe("No physical drives reported")
  })
  it("finds a drive by serial and hides the other drives and hosts", () => {
    const out = filterPhysical([bm, vm], disks, "serial-b")
    expect(out.map((e) => e.host.node)).toEqual(["bm"])
    expect(out[0].view.drives.map((d) => d.kname)).toEqual(["sdb"])
  })
  it("finds a drive by model, kernel name and holds", () => {
    expect(filterPhysical([bm], disks, "wdc a")[0].view.drives.map((d) => d.kname)).toEqual(["sda"])
    expect(filterPhysical([bm], disks, "sdb")[0].view.drives).toHaveLength(1)
    expect(filterPhysical([bm], disks, "md0")[0].view.drives.map((d) => d.kname)).toEqual(["sdb"])
  })
  it("keeps a host whose name matches, whole, but never one with no physical drive", () => {
    expect(filterPhysical([bm, vm], disks, "vm")).toEqual([])
    expect(filterPhysical([bm], disks, "bm")[0].view.drives).toHaveLength(2)
  })
})

describe("drive chains and columns", () => {
  const chains = (c: Partial<Disk>) => c
  const alpha = host({
    node: "alpha",
    name: "alpha",
    stacks: ["sdi", "sdf", "sda"].map((k) => stack(k, "disk", false, [diskRow(k, { component: `disk-${k}` })])),
  })
  const d = [
    disk("alpha", "disk-sdi", {
      holds: "md0 raid1 /, md7 raid1 /mnt/data",
      ...chains({
        chains: [
          { array: "md0", level: "raid1", component: "raid-md0", layers: ["lvm vg1-root"], mounts: ["/"] },
          { array: "md7", level: "raid1", component: "raid-md7", layers: ["encrypted"], mounts: ["/mnt/data"], stateLevel: "warning" },
        ],
      }),
    }),
    disk("alpha", "disk-sdf", { chains: [{ array: "md2", level: "raid1", layers: ["encrypted"], mounts: ["/media/backup"] }] }),
    disk("alpha", "disk-sda", { chains: [{ mounts: [] }] }),
  ]

  it("carries the chains and orders drives so array members sit together, no array last", () => {
    const v = physicalView(alpha, d)
    expect(v.drives.map((x) => x.kname)).toEqual(["sdi", "sdf", "sda"])
    expect(v.drives[0].chains).toHaveLength(2)
    expect(driveChipsText(v.drives[0])).toBe("md0 raid1 lvm vg1-root /, md7 raid1 encrypted /mnt/data")
    expect(driveChipsText(v.drives[2])).toBe("not mounted")
  })

  it("finds a drive by an encryption or lvm word", () => {
    expect(filterPhysical([alpha], d, "vg1-root")[0].view.drives.map((x) => x.kname)).toEqual(["sdi"])
  })

  it("has the default sets and the extra array and mount columns", () => {
    expect(DEFAULT_COLUMNS.desktop).toEqual(["drive", "model", "serial", "size", "used", "free", "health", "temp"])
    expect(DEFAULT_COLUMNS.narrow).toEqual(["drive", "health", "temp"])
    const ids = PHYSICAL_COLUMNS.map((c) => c.id)
    for (const id of ["driveplain", "array", "mount", "layer", "holds", "parts"]) expect(ids).toContain(id)
    const v = physicalView(alpha, d)
    const text = (id: string) => PHYSICAL_COLUMNS.find((c) => c.id === id)!.text(v.drives[0])
    expect(text("array")).toBe("md0 raid1, md7 raid1")
    expect(text("mount")).toBe("/, /mnt/data")
    expect(text("layer")).toBe("lvm vg1-root, encrypted")
  })

  it("reads a saved choice defensively", () => {
    expect(readColumnPrefs(null)).toEqual(DEFAULT_COLUMNS)
    expect(readColumnPrefs({ desktop: ["size", "nope", "size", "array"], narrow: [] })).toEqual({ desktop: ["size", "array"], narrow: DEFAULT_COLUMNS.narrow })
    expect(readColumnPrefs("x")).toEqual(DEFAULT_COLUMNS)
  })

  it("shows one used and free figure per chain, a dash-free empty text when none", () => {
    const withUsage = [
      disk("alpha", "disk-sdi", {
        chains: [
          { array: "md0", mounts: ["/"], usage: { mount: "/", usedPct: 41.2, totalBytes: 1000000000000, freeBytes: 588000000000 } },
          { array: "md7", mounts: ["/mnt/data"], usage: { mount: "/mnt/data", usedPct: 93, totalBytes: 2000000000000, freeBytes: 140000000000 } },
        ],
      }),
      disk("alpha", "disk-sdf", { chains: [{ array: "tank", mounts: [], usage: { usedPct: 64 } }] }),
      disk("alpha", "disk-sda", { chains: [{ mounts: [] }] }),
    ]
    const v = physicalView(alpha, withUsage)
    const col = (id: string) => PHYSICAL_COLUMNS.find((c) => c.id === id)!
    const [sdi, sdf, sda] = v.drives
    expect(col("used").text(sdi)).toBe("41 %, 93 %")
    expect(col("free").text(sdi)).toBe("588 GB, 140 GB")
    expect(col("used").text(sdf)).toBe("64 %")
    expect(col("free").text(sdf)).toBe("")
    expect(col("used").text(sda)).toBe("")
    expect(col("free").text(sda)).toBe("")
    expect(col("used").align).toBe("right")
  })

  it("moves a saved choice equal to the old default to the new one, and leaves others alone", () => {
    const old = ["drive", "model", "serial", "size", "health", "temp"]
    expect(readColumnPrefs({ desktop: old, narrow: ["drive", "health", "temp"] })).toEqual(DEFAULT_COLUMNS)
    expect(readColumnPrefs({ desktop: ["drive", "size", "health"], narrow: ["drive"] }).desktop).toEqual(["drive", "size", "health"])
    expect(readColumnPrefs({ desktop: [...old].reverse(), narrow: ["drive"] }).desktop).toEqual([...old].reverse())
    expect(readColumnPrefs({ desktop: old, narrow: ["drive"] }).narrow).toEqual(["drive"])
    expect(DEFAULT_COLUMNS.narrow).not.toContain("used")
  })

  it("lists every column in the chooser, chosen first, and toggles and moves", () => {
    const o = chooserOrder(["health", "drive"])
    expect(o.slice(0, 2)).toEqual([{ id: "health", on: true }, { id: "drive", on: true }])
    expect(o).toHaveLength(PHYSICAL_COLUMNS.length)
    expect(o.slice(2).every((x) => !x.on)).toBe(true)
    expect(toggleColumn(["drive"], "size", true)).toEqual(["drive", "size"])
    expect(toggleColumn(["drive", "size"], "size", false)).toEqual(["drive"])
    expect(toggleColumn(["drive"], "drive", false)).toEqual(["drive"])
    expect(moveColumn(["a", "b", "c"] as never, 0, 2)).toEqual(["b", "c", "a"])
    expect(moveColumn(["drive", "size"], 1, 5)).toEqual(["drive", "size"])
    expect(columnsOf(["size", "drive"]).map((c) => c.id)).toEqual(["size", "drive"])
  })
})
