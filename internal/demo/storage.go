package demo

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/state"
)

const (
	tankPool    = "zfs:tank"
	tankVdev    = "zfs:tank/raidz2-0"
	scratchPool = "zfs:scratch"
	passSerial  = "S5Y2NX0T123456A"
	passByID    = "/dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_" + passSerial
	hypervisor  = "orion"
	ciGuest     = "pike"
	gameGuest   = "marlin"
	appHost     = "nimbus"
	backupHost  = "kestrel"
	noStorage   = "wren"
)

func dev(id, typ string, parents ...string) disklayout.Device {
	return disklayout.Device{ID: id, Type: typ, Parents: parents}
}

// demoDiskDev is a physical disk of the demo list, as the agent's lsblk
// read shows it.
func demoDiskDev(kname, comp string) disklayout.Device {
	for _, d := range demoDisks {
		if d.comp != comp {
			continue
		}
		rota := d.rotation != "SSD"
		out := dev(kname, "disk")
		out.Size, out.Model, out.Serial, out.Component, out.Rota = int64(d.capacityGB*1e9), d.model, d.serial, comp, &rota
		out.Tran = "sata"
		if strings.HasPrefix(kname, "nvme") {
			out.Tran = "nvme"
		}
		return out
	}
	return dev(kname, "disk")
}

func part(id, parent, fstype string, size int64) disklayout.Device {
	d := dev(id, "part", parent)
	d.Size, d.FSType = size, fstype
	return d
}

func mdOf(id, level string, members ...string) disklayout.Device {
	d := dev(id, level, members...)
	d.MD = &disklayout.MD{Level: level, State: "active"}
	for i, m := range members {
		d.MD.Members = append(d.MD.Members, disklayout.MDMember{ID: m, Slot: i, Role: "active"})
	}
	return d
}

func storagePayload(at time.Time) disklayout.Payload {
	md0 := mdOf("md0", "raid1", "sda1", "sdb1")
	md0.Size, md0.FSType = 499000000000, "ext4"
	pool := dev(tankPool, "zpool", tankVdev)
	pool.Size, pool.ZFS = 47900000000000, &disklayout.ZFSState{State: "ONLINE"}
	vdev := dev(tankVdev, "vdev", "sdc1", "sdd1", "sde1", "sdf1", "sdg1", "sdh1")
	vdev.Vdev, vdev.ZFS = "raidz2", &disklayout.ZFSState{State: "ONLINE"}
	ds := func(name string) disklayout.Device {
		d := dev("zfs:tank/"+name, "dataset", tankPool)
		d.Mountpoint = "/tank/" + name
		return d
	}
	zpike := dev("zfs:tank/vm/vm-201-disk-0", "zvol", tankPool)
	zpike.KName, zpike.Size = "zd0", 68719476736
	scratch := dev(scratchPool, "zpool", "nvme0n1p1")
	scratch.Size, scratch.ZFS = 998000000000, &disklayout.ZFSState{State: "ONLINE"}
	work := dev("zfs:scratch/work", "dataset", scratchPool)
	work.Mountpoint = "/scratch"
	devs := []disklayout.Device{
		demoDiskDev("sda", "disk-2204e5f0a1c7"), part("sda1", "sda", "linux_raid_member", 499000000000),
		demoDiskDev("sdb", "disk-2204e5f0a1d3"), part("sdb1", "sdb", "linux_raid_member", 499000000000), md0,
	}
	for i, k := range []string{"sdc", "sdd", "sde", "sdf", "sdg", "sdh"} {
		devs = append(devs, demoDiskDev(k, "disk-zr5h3k0"+strconv.Itoa(i+1)), part(k+"1", k, "zfs_member", 7999000000000))
	}
	devs = append(devs,
		demoDiskDev("sdi", "disk-s5y2nx0t123456a"),
		demoDiskDev("nvme0n1", "disk-23144a800123"), part("nvme0n1p1", "nvme0n1", "zfs_member", 998000000000),
		pool, vdev, ds("media"), ds("photos"), ds("backup"), zpike, scratch, work)
	zd := func(id string, cksum int64) disklayout.ZFSDevice {
		return disklayout.ZFSDevice{Vdev: tankVdev, ID: id, Path: "/dev/disk/by-id/ata-ST8000VN004-2M2101_" + strings.ToUpper(id), State: "ONLINE", Cksum: cksum}
	}
	return disklayout.Payload{V: 1, At: at, Complete: true, Devices: devs, ZFSDevices: []disklayout.ZFSDevice{
		zd("sdc1", 0), zd("sdd1", 0), zd("sde1", 0), zd("sdf1", 23), zd("sdg1", 0), zd("sdh1", 0),
	}, Mounts: []disklayout.Mount{
		{Target: "/", Device: "md0", FSType: "ext4"},
		{Target: "/tank/media", Device: "zfs:tank/media", FSType: "zfs"},
		{Target: "/tank/photos", Device: "zfs:tank/photos", FSType: "zfs"},
		{Target: "/tank/backup", Device: "zfs:tank/backup", FSType: "zfs"},
		{Target: "/scratch", Device: "zfs:scratch/work", FSType: "zfs"},
	}}
}

// nimbusPayload is an NVMe with LUKS, then LVM: the volume group vg_nimbus
// holds root and docker.
func nimbusPayload(at time.Time) disklayout.Payload {
	crypt := dev("dm-0", "crypt", "nvme0n1p3")
	crypt.Name, crypt.Size, crypt.FSType = "cryptroot", 997000000000, "LVM2_member"
	root := dev("dm-1", "lvm", "dm-0")
	root.Name, root.Size, root.FSType = "vg_nimbus-root", 100000000000, "ext4"
	docker := dev("dm-2", "lvm", "dm-0")
	docker.Name, docker.Size, docker.FSType = "vg_nimbus-docker", 600000000000, "ext4"
	return disklayout.Payload{V: 1, At: at, Complete: true, Devices: []disklayout.Device{
		demoDiskDev("nvme0n1", "disk-50026b7685e0f2a1"),
		part("nvme0n1p1", "nvme0n1", "vfat", 536870912), part("nvme0n1p2", "nvme0n1", "ext4", 1073741824),
		part("nvme0n1p3", "nvme0n1", "crypto_LUKS", 997000000000), crypt, root, docker,
	}, ZFSDevices: []disklayout.ZFSDevice{}, Mounts: []disklayout.Mount{
		{Target: "/", Device: "dm-1", FSType: "ext4"},
		{Target: "/boot", Device: "nvme0n1p2", FSType: "ext4"},
		{Target: "/boot/efi", Device: "nvme0n1p1", FSType: "vfat"},
		{Target: "/var/lib/docker", Device: "dm-2", FSType: "ext4"},
		{Target: "/mnt/photos", Source: "orion:/tank/photos", FSType: "nfs4"},
	}}
}

// kestrelPayload is two HDDs in a mirror, under LUKS, then LVM: the volume
// group vg_backup holds restic and snapshots.
func kestrelPayload(at time.Time) disklayout.Payload {
	md1 := mdOf("md1", "raid1", "sda1", "sdb1")
	md1.Size = 3999000000000
	crypt := dev("dm-0", "crypt", "md1")
	crypt.Name, crypt.Size, crypt.FSType = "backup_crypt", 3997000000000, "LVM2_member"
	restic := dev("dm-1", "lvm", "dm-0")
	restic.Name, restic.Size, restic.FSType = "vg_backup-restic", 2800000000000, "ext4"
	snaps := dev("dm-2", "lvm", "dm-0")
	snaps.Name, snaps.Size, snaps.FSType = "vg_backup-snapshots", 1000000000000, "ext4"
	return disklayout.Payload{V: 1, At: at, Complete: true, Devices: []disklayout.Device{
		demoDiskDev("sda", "disk-wx12d2345678"), part("sda1", "sda", "linux_raid_member", 3999000000000),
		demoDiskDev("sdb", "disk-wx12d2349901"), part("sdb1", "sdb", "linux_raid_member", 3999000000000),
		md1, crypt, restic, snaps,
	}, ZFSDevices: []disklayout.ZFSDevice{}, Mounts: []disklayout.Mount{
		{Target: "/srv/restic", Device: "dm-1", FSType: "ext4"},
		{Target: "/srv/snapshots", Device: "dm-2", FSType: "ext4"},
	}}
}

func pikePayload(at time.Time) disklayout.Payload {
	vda := dev("vda", "disk")
	vda.Size, vda.Model = 68719476736, "QEMU HARDDISK"
	return disklayout.Payload{V: 1, At: at, Complete: true, Devices: []disklayout.Device{
		vda, part("vda1", "vda", "ext4", 68718428160),
	}, ZFSDevices: []disklayout.ZFSDevice{}, Mounts: []disklayout.Mount{
		{Target: "/", Device: "vda1", FSType: "ext4"},
	}}
}

func marlinPayload(at time.Time) disklayout.Payload {
	vda := dev("vda", "disk")
	vda.Size, vda.Model = 34359738368, "QEMU HARDDISK"
	return disklayout.Payload{V: 1, At: at, Complete: true, Devices: []disklayout.Device{
		vda, part("vda1", "vda", "ext4", 34358689792),
		demoDiskDev("sda", "disk-s5y2nx0t123456a"), part("sda1", "sda", "ext4", 999000000000),
	}, ZFSDevices: []disklayout.ZFSDevice{}, Mounts: []disklayout.Mount{
		{Target: "/", Device: "vda1", FSType: "ext4"},
		{Target: "/srv/games", Device: "sda1", FSType: "ext4"},
	}}
}

// feedLayouts sets what the agents of the sample hosts would publish: the
// manifests, the guest disk items, the raid, pool and filesystem items, and
// the storage payloads.
func feedLayouts(st *state.State, tr *disklayout.Tracker, t time.Time) {
	const version = "1.5.0"
	for _, h := range []struct{ id, kind, parent string }{
		{hypervisor, "host", ""}, {ciGuest, "vm", hypervisor}, {gameGuest, "vm", hypervisor},
		{appHost, "host", ""}, {backupHost, "host", ""},
	} {
		st.EnsureNode(h.id, "host", "server-status")
		st.SetAgentManifest(h.id, state.AgentManifest{Version: version, Hostname: h.id, Kind: h.kind, Parent: h.parent,
			Features: []string{"smart", "docker", "storage"}, Interval: 30 * time.Second, At: t})
	}
	// The agent before storage layouts: no storage feature, nothing published.
	st.EnsureNode(noStorage, "host", "server-status")
	st.SetAgentManifest(noStorage, state.AgentManifest{Version: "1.4.1", Hostname: noStorage, Kind: "host",
		Features: []string{"smart", "docker"}, Interval: 30 * time.Second, At: t})

	obs := func(node, key, raw string, kind state.Kind) {
		st.Observe(state.Observation{Node: node, Key: key, Source: "server-status", Raw: raw, Kind: kind, At: t})
	}
	num := func(node, key string, v float64) {
		obs(node, key, strconv.FormatFloat(v, 'f', -1, 64), state.KindNumber)
	}
	obs(hypervisor, "raid-md0/raid_state", "active", state.KindText)
	num(hypervisor, "raid-md0/raid_active_devices", 2)
	num(hypervisor, "raid-md0/raid_total_devices", 2)
	obs(hypervisor, "raid-md0/raid_degraded", "false", state.KindBool)
	obs(hypervisor, "pool-tank/pool_health", "ONLINE", state.KindText)
	num(hypervisor, "pool-tank/pool_capacity", 64)
	obs(hypervisor, "pool-scratch/pool_health", "ONLINE", state.KindText)
	num(hypervisor, "pool-scratch/pool_capacity", 12)
	num(hypervisor, "fs_usage/root", 34)
	num(hypervisor, "fs_usage/tank-media", 71)
	num(hypervisor, "fs_usage/tank-photos", 58)
	num(hypervisor, "fs_usage/tank-backup", 44)
	num(hypervisor, "fs_usage/scratch", 12)
	num(hypervisor, "fs_total_bytes/root", 499000000000)
	num(hypervisor, "fs_total_bytes/tank-media", 22000000000000)
	num(hypervisor, "fs_total_bytes/tank-photos", 8000000000000)
	num(hypervisor, "fs_total_bytes/tank-backup", 12000000000000)
	num(hypervisor, "fs_total_bytes/scratch", 998000000000)
	obs(backupHost, "raid-md1/raid_state", "active", state.KindText)
	num(backupHost, "raid-md1/raid_active_devices", 2)
	num(backupHost, "raid-md1/raid_total_devices", 2)
	obs(backupHost, "raid-md1/raid_degraded", "false", state.KindBool)
	num(backupHost, "fs_usage/srv-restic", 78)
	num(backupHost, "fs_usage/srv-snapshots", 52)
	num(backupHost, "fs_total_bytes/srv-restic", 2800000000000)
	num(backupHost, "fs_total_bytes/srv-snapshots", 1000000000000)
	num(appHost, "fs_usage/root", 41)
	num(appHost, "fs_usage/var-lib-docker", 67)
	num(appHost, "fs_total_bytes/root", 100000000000)
	num(appHost, "fs_total_bytes/var-lib-docker", 600000000000)
	num(ciGuest, "fs_usage/root", 52)
	num(gameGuest, "fs_usage/root", 38)
	num(gameGuest, "fs_usage/srv-games", 67)
	num(ciGuest, "fs_total_bytes/root", 68718428160)
	num(gameGuest, "fs_total_bytes/root", 34358689792)
	num(gameGuest, "fs_total_bytes/srv-games", 999000000000)

	guest := func(node, attrs string) {
		obs(node, "pve/guest_disks", "1", state.KindNumber)
		st.SetItemAttributes(node, "pve/guest_disks", "server-status", []byte(attrs))
	}
	guest(ciGuest, `{"vmid":201,"type":"qemu","pveNode":"orion","disks":[{"bus":"virtio0","volume":"tank:vm-201-disk-0"}]}`)
	guest(gameGuest, `{"vmid":202,"type":"qemu","pveNode":"orion","disks":[{"bus":"virtio0","volume":"tank:vm-202-disk-0"},{"bus":"sata0","device":"`+passByID+`"}]}`)

	for node, p := range map[string]disklayout.Payload{
		hypervisor: storagePayload(t), ciGuest: pikePayload(t), gameGuest: marlinPayload(t),
		appHost: nimbusPayload(t), backupHost: kestrelPayload(t),
	} {
		if b, err := json.Marshal(p); err == nil {
			tr.Topic(node, b, false)
		}
	}
}

// RunLayouts feeds the sample storage layouts of -demo once a minute
// through the real tracker, as agents would: a storage server with an md
// root mirror, a raidz2 pool with checksum errors on one member, a scratch
// pool, a zvol and a passed-through disk for its two VMs, an app server
// with LUKS and LVM, a backup box with a mirror under LUKS and LVM, and a
// host whose agent does not publish layouts yet.
func RunLayouts(ctx context.Context, st *state.State, tr *disklayout.Tracker, now func() time.Time) {
	feedLayouts(st, tr, now())
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			feedLayouts(st, tr, now())
		}
	}
}
