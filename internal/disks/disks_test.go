package disks

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func f(v float64) *float64 { return &v }
func b(v bool) *bool       { return &v }

func TestScore(t *testing.T) {
	tests := []struct {
		name  string
		d     Disk
		score int
		// labels are the reasons expected, in order, with their points.
		reasons []Reason
	}{
		{"nothing reported", Disk{}, 100, nil},
		{"healthy ssd", Disk{Temperature: f(38), Reallocated: f(0), Pending: f(0), PercentUsed: f(3), AvailableSpare: f(100), Rotation: "SSD"}, 100, nil},
		{"healthy hdd with a recent test", Disk{Temperature: f(33), Rotation: "7200 rpm", SelfTest: "passed", SelfTestAgeHours: f(100)}, 100, nil},
		{"old agent: no self-test data costs nothing", Disk{Temperature: f(30), Rotation: "5400 rpm"}, 100, nil},
		{"one pending sector", Disk{Pending: f(1)}, 80, []Reason{{"1 pending sectors", -20}}},
		{"pending sectors cap at 45", Disk{Pending: f(500)}, 55, []Reason{{"500 pending sectors", -45}}},
		{"offline uncorrectable", Disk{OfflineUncor: f(3)}, 76, []Reason{{"3 offline uncorrectable sectors", -24}}},
		{"reallocated tiers 4", Disk{Reallocated: f(4)}, 95, []Reason{{"4 reallocated sectors", -5}}},
		{"reallocated tiers 5", Disk{Reallocated: f(5)}, 90, []Reason{{"5 reallocated sectors", -10}}},
		{"reallocated tiers 20", Disk{Reallocated: f(20)}, 80, []Reason{{"20 reallocated sectors", -20}}},
		{"reallocated tiers 100", Disk{Reallocated: f(100)}, 70, []Reason{{"100 reallocated sectors", -30}}},
		{"media errors", Disk{MediaErrors: f(2)}, 80, []Reason{{"2 media errors", -20}}},
		{"media errors many", Disk{MediaErrors: f(10)}, 60, []Reason{{"10 media errors", -40}}},
		{"crc errors are small", Disk{CRCErrors: f(3)}, 97, []Reason{{"3 CRC errors", -3}}},
		{"crc errors many", Disk{CRCErrors: f(250)}, 90, []Reason{{"250 CRC errors", -10}}},
		{"wear 49", Disk{PercentUsed: f(49)}, 100, nil},
		{"wear 50", Disk{PercentUsed: f(50)}, 90, []Reason{{"50 % of the rated writes used", -10}}},
		{"wear 85", Disk{PercentUsed: f(85)}, 75, []Reason{{"85 % of the rated writes used", -25}}},
		{"wear 100", Disk{PercentUsed: f(100)}, 50, []Reason{{"100 % of the rated writes used", -50}}},
		{"spare 49", Disk{AvailableSpare: f(49)}, 90, []Reason{{"49 % spare left", -10}}},
		{"spare 5", Disk{AvailableSpare: f(5)}, 60, []Reason{{"5 % spare left", -40}}},
		{"ssd at 69 is fine", Disk{Temperature: f(69), Rotation: "SSD"}, 100, nil},
		{"ssd at 72", Disk{Temperature: f(72), Rotation: "SSD"}, 95, []Reason{{"72 °C", -5}}},
		{"ssd at 82", Disk{Temperature: f(82)}, 70, []Reason{{"82 °C", -30}}},
		{"hdd at 44 is fine", Disk{Temperature: f(44), Rotation: "7200 rpm"}, 100, nil},
		{"hdd at 46", Disk{Temperature: f(46), Rotation: "7200 rpm"}, 95, []Reason{{"46 °C", -5}}},
		{"hdd at 56", Disk{Temperature: f(56), Rotation: "5400 rpm"}, 70, []Reason{{"56 °C", -30}}},
		{"same 56 on an ssd is cheaper", Disk{Temperature: f(56), Rotation: "SSD"}, 100, nil},
		{"self-test 31 days old", Disk{SelfTest: "passed", SelfTestAgeHours: f(745)}, 95, []Reason{{"last self-test 31 days ago", -5}}},
		{"self-test exactly 30 days old", Disk{SelfTest: "passed", SelfTestAgeHours: f(720)}, 100, nil},
		{"never self-tested", Disk{SelfTest: "none"}, 95, []Reason{{"never self-tested", -5}}},
		{"test running", Disk{SelfTest: "in progress", SelfTestAgeHours: f(900)}, 100, nil},
		{"aborted test is not a failure", Disk{SelfTest: "aborted", SelfTestAgeHours: f(10)}, 100, nil},
		{"failed test caps at 10", Disk{SelfTest: "failed", SelfTestAgeHours: f(10)}, 10, []Reason{{"self-test failed", -90}}},
		{"overall failed caps at 5", Disk{Failed: b(true)}, 5, []Reason{{"SMART overall status failed", -95}}},
		{"overall ok does nothing", Disk{Failed: b(false)}, 100, nil},
		{"failed and failed test", Disk{Failed: b(true), SelfTest: "failed", SelfTestAgeHours: f(1)}, 5,
			[]Reason{{"SMART overall status failed", -5}, {"self-test failed", -90}}},
		{"failed with penalties already below the cap", Disk{Failed: b(true), Pending: f(100), Reallocated: f(200), MediaErrors: f(50)}, 0,
			[]Reason{{"SMART overall status failed", 0}, {"100 pending sectors", -45}, {"50 media errors", -40}, {"200 reallocated sectors", -30}}},
		{"penalties add up and worst comes first", Disk{Pending: f(2), Reallocated: f(6), CRCErrors: f(1), Temperature: f(50), Rotation: "7200 rpm"}, 100 - 22 - 10 - 3 - 15,
			[]Reason{{"2 pending sectors", -22}, {"50 °C", -15}, {"6 reallocated sectors", -10}, {"1 CRC errors", -3}}},
		{"never below zero", Disk{Pending: f(100), OfflineUncor: f(100), Reallocated: f(500), MediaErrors: f(500)}, 0,
			[]Reason{{"100 pending sectors", -45}, {"100 offline uncorrectable sectors", -45}, {"500 media errors", -40}, {"500 reallocated sectors", -30}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			score, reasons := Score(tc.d)
			if score != tc.score {
				t.Errorf("score %d, want %d (reasons %v)", score, tc.score, reasons)
			}
			if len(reasons) != len(tc.reasons) {
				t.Fatalf("reasons %v, want %v", reasons, tc.reasons)
			}
			for i := range reasons {
				if reasons[i] != tc.reasons[i] {
					t.Errorf("reason %d is %v, want %v", i, reasons[i], tc.reasons[i])
				}
			}
		})
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func feed(st *state.State, at time.Time, node, key, raw string) {
	st.Observe(state.Observation{Node: node, Key: key, Source: "server-status", Raw: raw, At: at})
}

func TestCollectAndService(t *testing.T) {
	c := &clock{time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.EnsureNode("orion", "host", "server-status")
	st.SetNodeInfo("orion", "ORION", "", "server-status")
	comp := "disk-wd1234"
	feed(st, c.t, "orion", comp+"/disk_temperature", "52")
	feed(st, c.t, "orion", comp+"/disk_pending_sectors", "3")
	feed(st, c.t, "orion", comp+"/disk_power_on_hours", "40000")
	feed(st, c.t, "orion", comp+"/disk_rotation", "7200 rpm")
	feed(st, c.t, "orion", comp+"/disk_model", "WDC WD40EFRX")
	feed(st, c.t, "orion", comp+"/disk_health", "OFF")
	st.SetItemMeta("orion", comp+"/disk_temperature", "server-status", state.Meta{Name: "ORION Disk sda Temperature", Unit: "°C", Kind: state.KindNumber})
	// a second host with a disk that has no self-test items, and a non-disk item
	feed(st, c.t, "kestrel", "disk-abc/disk_temperature", "30")
	feed(st, c.t, "kestrel", "cpu_usage", "5")

	rows := Collect(st, "")
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	w := rows[0]
	if w.ID != comp || w.Host != "orion" || w.HostName != "ORION" || w.Name != "Disk sda" || w.Model != "WDC WD40EFRX" || w.SSD {
		t.Errorf("row %+v", w)
	}
	// 3 pending: 24, 52 C on an HDD: 15
	if w.Score != 61 || len(w.Reasons) != 2 || w.SelfTest != nil {
		t.Errorf("score %d reasons %v selftest %v", w.Score, w.Reasons, w.SelfTest)
	}
	if rows[1].Score != 100 || rows[1].Host != "kestrel" || rows[1].Name != "disk-abc" {
		t.Errorf("second row %+v", rows[1])
	}
	if one := Collect(st, "kestrel"); len(one) != 1 {
		t.Errorf("one host: %+v", one)
	}

	svc := &Service{State: st}
	svc.Update()
	key := ScoreKey(comp)
	var got state.Item
	for _, it := range st.Items("orion") {
		if it.Key == key {
			got = it
		}
	}
	if got.Value != "61" || got.Kind != state.KindNumber || got.Name != "Disk sda health score" || !got.Seen.Equal(c.t) {
		t.Fatalf("score item %+v", got)
	}
	var a attrs
	if err := json.Unmarshal(got.Attributes, &a); err != nil || len(a.Reasons) != 2 || a.Reasons[0].Points != -24 {
		t.Fatalf("attributes %s: %v", got.Attributes, err)
	}
	// The score item is not an input: collecting again gives the same rows.
	if again := Collect(st, ""); len(again) != 2 || again[0].Score != 61 {
		t.Errorf("rows after the update %+v", again)
	}

	// Nothing changed: no write, so no notification of its own.
	ch, cancel := st.Subscribe()
	defer cancel()
	svc.Update()
	select {
	case <-ch:
		t.Error("an update without a change wrote to the state")
	default:
	}

	// A new pending count changes the score; a self-test failure caps it.
	c.t = c.t.Add(time.Minute)
	feed(st, c.t, "orion", comp+"/disk_pending_sectors", "0")
	feed(st, c.t, "orion", comp+"/disk_self_test_status", "failed")
	svc.Update()
	for _, it := range st.Items("orion") {
		if it.Key == key {
			got = it
		}
	}
	if got.Value != "10" || !got.Seen.Equal(c.t) {
		t.Errorf("after the failed self-test %+v", got)
	}
}

func TestRetainedValuesWriteNoScore(t *testing.T) {
	c := &clock{time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.Observe(state.Observation{Node: "h", Key: "disk-x/disk_temperature", Source: "server-status", Raw: "40"})
	(&Service{State: st}).Update()
	for _, it := range st.Items("h") {
		if it.Key == ScoreKey("disk-x") {
			t.Errorf("score written from a retained value: %+v", it)
		}
	}
}

func TestVirtualAndEvidencelessDisksSkipped(t *testing.T) {
	c := &clock{time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.EnsureNode("h", "host", "server-status")
	feed(st, c.t, "h", "disk-wd1234/disk_temperature", "45")
	feed(st, c.t, "h", "disk-wd1234/disk_rotation", "7200 rpm")
	feed(st, c.t, "h", "disk-nbd0/disk_rotation", "SSD")
	// A virtual name is skipped even when it carries a value.
	feed(st, c.t, "h", "disk-loop3/disk_temperature", "30")
	// No SMART evidence: only the rotation the agent always publishes.
	feed(st, c.t, "h", "disk-unknown/disk_rotation", "SSD")

	rows := Collect(st, "")
	if len(rows) != 1 || rows[0].ID != "disk-wd1234" {
		t.Fatalf("rows %+v", rows)
	}
	if len(rows[0].Reasons) != 1 || rows[0].Reasons[0].Label != "45 °C" {
		t.Errorf("reasons %+v", rows[0].Reasons)
	}

	// A score item written earlier for a skipped component is removed.
	st.Observe(state.Observation{Node: "h", Key: ScoreKey("disk-nbd0"), Source: Source, Raw: "100", Kind: state.KindNumber, At: c.t})
	st.Observe(state.Observation{Node: "h", Key: ScoreKey("disk-unknown"), Source: Source, Raw: "100", Kind: state.KindNumber, At: c.t})
	(&Service{State: st}).Update()
	keys := map[string]bool{}
	for _, it := range st.Items("h") {
		keys[it.Key] = true
	}
	if keys[ScoreKey("disk-nbd0")] || keys[ScoreKey("disk-unknown")] {
		t.Errorf("score items of skipped disks remain: %v", keys)
	}
	if !keys[ScoreKey("disk-wd1234")] {
		t.Errorf("score item of the real disk is missing: %v", keys)
	}
	if gone := st.TakeGone(); len(gone) != 2 {
		t.Errorf("gone %v", gone)
	}
}

func TestTemperatureLabelIsExact(t *testing.T) {
	_, rs := Score(Disk{Temperature: f(45), Rotation: "7200 rpm"})
	if len(rs) != 1 || rs[0].Label != "45 \u00b0C" {
		t.Fatalf("reasons %+v", rs)
	}
	if b, _ := json.Marshal(rs[0]); string(b) != `{"label":"45 °C","points":-5}` {
		t.Errorf("json %s", b)
	}
}

func TestOnScoreCalledOnChange(t *testing.T) {
	c := &clock{time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.EnsureNode("h", "host", "server-status")
	feed(st, c.t, "h", "disk-wd1234/disk_pending_sectors", "0")
	feed(st, c.t, "h", "disk-wd1234/disk_model", "Example HDD")
	type call struct {
		node, comp string
		score      float64
	}
	var calls []call
	svc := &Service{State: st}
	svc.SetOnScore(func(node, comp string, score float64, _ time.Time) { calls = append(calls, call{node, comp, score}) })
	svc.Update()
	svc.Update() // nothing changed: no call
	if len(calls) != 1 || calls[0].node != "h" || calls[0].comp != "disk-wd1234" || calls[0].score != 100 {
		t.Fatalf("calls after the first update: %+v", calls)
	}
	c.t = c.t.Add(time.Minute)
	feed(st, c.t, "h", "disk-wd1234/disk_pending_sectors", "5")
	svc.Update()
	if len(calls) != 2 || calls[1].score >= 100 {
		t.Fatalf("calls after a change: %+v", calls)
	}
}

func TestATAItemsDoNotMoveHealthScore(t *testing.T) {
	c := &clock{time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.EnsureNode("orion", "host", "server-status")
	comp := "disk-wd1234"
	feed(st, c.t, "orion", comp+"/disk_temperature", "52")
	feed(st, c.t, "orion", comp+"/disk_pending_sectors", "3")
	feed(st, c.t, "orion", comp+"/disk_rotation", "7200 rpm")
	before := Collect(st, "orion")
	if len(before) != 1 {
		t.Fatalf("rows %+v", before)
	}
	feed(st, c.t, "orion", comp+"/ata_exceptions", "50")
	feed(st, c.t, "orion", comp+"/ata_link_errors_recent", "9")
	feed(st, c.t, "orion", comp+"/ata_disabled_recent", "1")
	after := Collect(st, "orion")
	if len(after) != 1 || after[0].Score != before[0].Score || len(after[0].Reasons) != len(before[0].Reasons) {
		t.Fatalf("score moved: before %+v after %+v", before[0], after[0])
	}
}
