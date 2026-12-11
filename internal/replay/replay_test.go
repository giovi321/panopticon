package replay_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/replay"
)

var start = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

// synthetic writes a recording: every 30 s each host publishes availability
// and last_seen, except while it is down, when it publishes only offline.
// orion is down from 10:05 to 10:09.
func synthetic(t *testing.T, hosts []string, down func(host string, at time.Time) bool, disk string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := replay.NewWriter(&buf)
	write := func(m replay.Message) {
		if err := w.Write(m); err != nil {
			t.Fatal(err)
		}
	}
	// A retained message replayed by the broker on subscribe.
	write(replay.NewMessage(start, "server-status/orion/fs_usage/root", []byte("40"), true))
	for at := start; !at.After(start.Add(20 * time.Minute)); at = at.Add(30 * time.Second) {
		for _, h := range hosts {
			if down(h, at) {
				write(replay.NewMessage(at, "server-status/"+h+"/availability", []byte("offline"), false))
				continue
			}
			write(replay.NewMessage(at, "server-status/"+h+"/availability", []byte("online"), false))
			write(replay.NewMessage(at, "server-status/"+h+"/last_seen", []byte(at.Format(time.RFC3339)), false))
			if h == "orion" && disk != "" {
				write(replay.NewMessage(at, "server-status/orion/fs_usage/root", []byte(disk), false))
			}
		}
	}
	return buf.Bytes()
}

func outage(h string, at time.Time) bool {
	return (h == "orion" || h == "pike") && !at.Before(start.Add(5*time.Minute)) && at.Before(start.Add(9*time.Minute))
}

func within(t *testing.T, what string, got, from time.Time, slack time.Duration) {
	t.Helper()
	if got.Before(from) || got.After(from.Add(slack)) {
		t.Errorf("%s at %s, want within %s of %s", what, got.Format("15:04:05"), slack, from.Format("15:04:05"))
	}
}

func TestRecordAndReplayRoundTrip(t *testing.T) {
	raw := synthetic(t, []string{"orion"}, outage, "")
	msgs, err := replay.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !msgs[0].Retained || msgs[0].Payload != "40" {
		t.Fatalf("first message %+v", msgs[0])
	}
	res, err := replay.Run(msgs, replay.Options{Settle: 180 * time.Second, BootGrace: 300 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 {
		t.Fatalf("issues %+v", res.Issues)
	}
	p := res.Issues[0]
	if p.Node != "orion" || p.Rule != "Machine unreachable" {
		t.Fatalf("%+v", p)
	}
	// Offline at 10:05, raise after 2 min; online at 10:09, clear after 1 min.
	within(t, "opened", p.Opened, start.Add(7*time.Minute), 16*time.Second)
	within(t, "closed", p.Resolved, start.Add(10*time.Minute), 16*time.Second)

	var text bytes.Buffer
	res.Text(&text, nil)
	if !strings.Contains(text.String(), "orion unreachable [orion, Machine unreachable, critical]") {
		t.Fatalf("text:\n%s", text.String())
	}
	// JSON round trip, as replay -json and compare use it.
	b, _ := json.Marshal(res)
	var back replay.Result
	if err := json.Unmarshal(b, &back); err != nil || len(back.Issues) != 1 || !back.Issues[0].Opened.Equal(p.Opened) {
		t.Fatalf("json %v %+v", err, back)
	}
}

func TestReplayThreshold(t *testing.T) {
	msgs, err := replay.Read(bytes.NewReader(synthetic(t, []string{"orion"}, func(string, time.Time) bool { return false }, "95")))
	if err != nil {
		t.Fatal(err)
	}
	res, err := replay.Run(msgs, replay.Options{Settle: 180 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || res.Issues[0].Rule != "Disk usage" || !res.Issues[0].Resolved.IsZero() {
		t.Fatalf("%+v", res.Issues)
	}
	within(t, "disk opened", res.Issues[0].Opened, start.Add(5*time.Minute), 16*time.Second)
}

func TestReplayFoldsWithTheMap(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "topo", "testdata", "outage-dependencies.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := replay.Read(bytes.NewReader(synthetic(t, []string{"orion", "pike"}, outage, "")))
	if err != nil {
		t.Fatal(err)
	}
	res, err := replay.Run(msgs, replay.Options{Settle: 180 * time.Second, BootGrace: 300 * time.Second, MapFile: body})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || res.Issues[0].Node != "orion" || len(res.Issues[0].Folds) != 1 ||
		res.Issues[0].Folds[0].Node != "pike" {
		t.Fatalf("%+v", res.Issues)
	}
}

func TestReadSkipsATruncatedLastLine(t *testing.T) {
	raw := synthetic(t, []string{"orion"}, outage, "")
	cut := append(append([]byte{}, raw...), []byte(`{"t":"2026-12-07T10:2`)...)
	msgs, err := replay.Read(bytes.NewReader(cut))
	if err != nil {
		t.Fatal(err)
	}
	full, _ := replay.Read(bytes.NewReader(raw))
	if len(msgs) != len(full) {
		t.Fatalf("%d messages, want %d", len(msgs), len(full))
	}
	bad := append([]byte(`not json`+"\n"), raw...)
	if _, err := replay.Read(bytes.NewReader(bad)); err == nil {
		t.Fatal("a bad line in the middle must fail")
	}
}

func TestBinaryPayloadRoundTrip(t *testing.T) {
	m := replay.NewMessage(start, "x/y", []byte{0xff, 0x00, 'a'}, false)
	if !m.B64 {
		t.Fatal("not base64")
	}
	b, err := m.Bytes()
	if err != nil || !bytes.Equal(b, []byte{0xff, 0x00, 'a'}) {
		t.Fatalf("%v %v", b, err)
	}
}

func TestCompare(t *testing.T) {
	ps := []replay.Issue{
		{ID: 1, Node: "orion", Title: "orion unreachable", Opened: start.Add(7 * time.Minute), Resolved: start.Add(10 * time.Minute),
			Folds: []replay.Fold{{Node: "pike", Name: "pike", At: start.Add(7 * time.Minute)}}},
		{ID: 2, Node: "kestrel", Title: "disk at 91 %", Opened: start.Add(time.Hour)},
	}
	csv := "time,host,text\n" +
		"2026-12-07 11:08:00,ORION,ORION is down\n" + // local time = 10:08 UTC, opened +1 min
		"2026-12-07T10:09:30Z,pike,\"PIKE is down, unreachable\"\n" + // folded
		"2026-12-07T10:11:00Z,orion,Recovered: ORION is back\n" +
		"2026-12-07T13:00:00Z,heron,temperature 80\n" // nothing in the replay
	loc, _ := time.LoadLocation("Europe/Zurich")
	alerts, err := replay.ReadAlerts(strings.NewReader(csv), loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 4 || alerts[1].Text != "PIKE is down, unreachable" {
		t.Fatalf("%+v", alerts)
	}
	c := replay.Compare(ps, alerts, 5*time.Minute)
	if len(c.Matches) != 3 || len(c.Misses) != 1 || len(c.Extras) != 1 {
		t.Fatalf("%+v", c)
	}
	hows := []string{c.Matches[0].How, c.Matches[1].How, c.Matches[2].How}
	if strings.Join(hows, ",") != "opened,folded,recovered" || c.Matches[0].Delta != -time.Minute {
		t.Fatalf("matches %+v", c.Matches)
	}
	if c.Misses[0].Host != "heron" || c.Extras[0].ID != 2 {
		t.Fatalf("%+v", c)
	}
	// Outside the tolerance nothing matches.
	if c := replay.Compare(ps, alerts, 30*time.Second); len(c.Matches) != 0 {
		t.Fatalf("%+v", c.Matches)
	}
	var out bytes.Buffer
	c.Text(&out, time.UTC)
	if !strings.Contains(out.String(), "3 matched, 1 missed") {
		t.Fatalf("%s", out.String())
	}
	if _, err := replay.ReadAlerts(strings.NewReader("yesterday,a,b\n"), nil); err == nil {
		t.Fatal("bad time accepted")
	}
}
