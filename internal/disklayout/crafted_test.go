package disklayout

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// layered builds a disk followed by k layers of two devices of the given type,
// each listing both devices of the layer below as parents.
func layered(k int, typ string, md bool) Payload {
	p := Payload{V: 1, Complete: true}
	p.Devices = append(p.Devices, Device{ID: "d0", Type: "disk", Component: "disk-a"})
	below := []string{"d0"}
	for i := 1; i <= k; i++ {
		var cur []string
		for _, s := range []string{"a", "b"} {
			d := Device{ID: fmt.Sprintf("%s%d", s, i), Type: typ, Parents: below}
			if md {
				d.MD = &MD{Level: "raid1"}
			}
			p.Devices = append(p.Devices, d)
			cur = append(cur, d.ID)
		}
		below = cur
	}
	return p
}

// within fails the test when f does not return before the deadline.
func within(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("did not return within %v", d)
	}
}

func TestChainsCraftedLayersAreBounded(t *testing.T) {
	p := layered(40, "layer", false)
	within(t, 10*time.Second, func() { chainsFor(Host{}, p, "disk-a", nil, nil) })
}

func TestChainsCraftedLayersWithDistinctLayerNamesAreBounded(t *testing.T) {
	p := layered(40, "lvm", false)
	for i := range p.Devices {
		p.Devices[i].Name = p.Devices[i].ID
	}
	within(t, 10*time.Second, func() { chainsFor(Host{}, p, "disk-a", nil, nil) })
}

func TestStacksCraftedHeadLayersAreBounded(t *testing.T) {
	p := layered(40, "raid1", true)
	within(t, 10*time.Second, func() { buildStacks(p) })
}

func TestChainsDeepLayersWithLongNamesAreBounded(t *testing.T) {
	p := layered(900, "lvm", false)
	long := strings.Repeat("n", 200)
	for i := range p.Devices {
		p.Devices[i].Name = long + p.Devices[i].ID
	}
	within(t, 10*time.Second, func() { chainsFor(Host{}, p, "disk-a", nil, nil) })
}

func TestChainsAllManyDisksOfOneComponentAreBounded(t *testing.T) {
	p := layered(900, "lvm", false)
	for i := range p.Devices {
		p.Devices[i].Name = strings.Repeat("n", 200) + p.Devices[i].ID
	}
	p.Devices = p.Devices[1:]
	var below []string
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("d%d", i)
		p.Devices = append(p.Devices, Device{ID: id, Type: "disk", Component: "disk-a"})
		p.Mounts = append(p.Mounts, Mount{Target: "/m" + id, Device: id, FSType: "ext4"})
		below = append(below, id)
	}
	for i := range p.Devices {
		if p.Devices[i].ID == "a1" || p.Devices[i].ID == "b1" {
			p.Devices[i].Parents = below
		}
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := joinTracker(t)
	feedJSON(t, tr, "h", string(body))
	within(t, 10*time.Second, func() { tr.ChainsAll()("h", "disk-a") })
}
