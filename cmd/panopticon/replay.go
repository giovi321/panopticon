package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/replay"
	"github.com/giovi321/panopticon/internal/store"
)

// record subscribes to the server-status topics like the live service
// and appends every message with its time to a JSON lines file. It uses its
// own MQTT client id, so it never takes the live service's session over.
//
//	panopticon record -out week.jsonl [-database panopticon.db]
func record(args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	dbPath := fs.String("database", "", "database whose default MQTT broker is recorded (required; PANOPTICON_DATABASE is ignored)")
	out := fs.String("out", "", "recording to append to (JSON lines)")
	clientID := fs.String("client-id", "", "MQTT client id; default the config's client_id plus -record")
	until := fs.String("until", "", "stop at this time (RFC 3339) and exit 0; started after it, record nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("record needs -out")
	}
	end, over, err := recordEnd(*until, time.Now())
	if err != nil {
		return err
	}
	if over {
		log.Info("recording window is over; nothing recorded", "until", *until)
		return nil
	}
	path, err := explicitDatabase("record", *dbPath)
	if err != nil {
		return err
	}
	cfg, err := storedConfig(path, os.Getenv)
	if err != nil {
		return err
	}
	bc, err := recordBroker(cfg, os.Getenv, true)
	if err != nil {
		return err
	}
	id := *clientID
	if id == "" {
		id = bc.ClientID + "-record"
	}
	if id == bc.ClientID {
		return fmt.Errorf("client id %q is the live service's; the broker would drop one of the two", id)
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	w := replay.NewWriter(f)
	msgs := make(chan replay.Message, 4096)
	ss := &ingest.ServerStatus{Base: bc.BaseTopic, Discovery: bc.DiscoveryPrefix}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !end.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end)
		defer cancel()
	}
	ingest.StartMQTT(ctx, ingest.MQTTOptions{Broker: bc.Broker, Username: bc.Username, Password: bc.Password,
		ClientID: id, Topics: ss.Topics()}, func(topic string, payload []byte, retained bool) {
		select {
		case msgs <- replay.NewMessage(time.Now(), topic, payload, retained):
		default:
			log.Warn("recorder behind: message dropped", "topic", topic)
		}
	}, log)
	log.Info("recording", "out", *out, "client_id", id, "topics", ss.Topics())
	n := 0
	for {
		select {
		case <-ctx.Done():
			log.Info("recording stopped", "messages", n)
			return nil
		case m := <-msgs:
			if err := w.Write(m); err != nil {
				return err
			}
			n++
		}
	}
}

// runReplay replays a recording through the engine on a fake clock with a
// temporary database and prints the issues that would have opened.
//
//	panopticon replay -in week.jsonl [-database panopticon.db] [-rules-from copy.db] [-map outage-dependencies.json] [-json out.json]
//
// recordEnd parses -until. over is true when the time has already passed, so
// a recorder restarted after its window (a later "compose up") exits at once.
func recordEnd(until string, now time.Time) (end time.Time, over bool, err error) {
	if until == "" {
		return time.Time{}, false, nil
	}
	end, err = time.Parse(time.RFC3339, until)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("-until %q: want RFC 3339, for example 2026-12-14T17:30:00Z", until)
	}
	return end, !now.Before(end), nil
}

func runReplay(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	dbPath := fs.String("database", "", "database whose settings are used (topics, stale_after, settle_window, boot_grace); the defaults when none is given; PANOPTICON_DATABASE is ignored")
	in := fs.String("in", "", "recording made by panopticon record")
	rulesFrom := fs.String("rules-from", "", "a copy of the live database: its rules, nodes and links are used (never the live file)")
	mapFile := fs.String("map", "", "outage-dependencies.json to import into the map")
	jsonOut := fs.String("json", "", "also write the result as JSON to this file (- for stdout instead of text)")
	tail := fs.Duration("tail", 0, "keep the clock running this long after the last message")
	tz := fs.String("tz", "UTC", "time zone of the printed times")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *in == "" {
		return errors.New("replay needs -in")
	}
	cfg := config.Default()
	if *dbPath != "" {
		if !fileExists(*dbPath) {
			return fmt.Errorf("database %s does not exist", *dbPath)
		}
		var err error
		if cfg, err = storedConfig(*dbPath, os.Getenv); err != nil {
			return err
		}
	}
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		return err
	}
	f, err := os.Open(*in)
	if err != nil {
		return err
	}
	msgs, err := replay.Read(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", *in, err)
	}
	base, disco := cfg.MQTT.ServerStatus.BaseTopic, cfg.MQTT.ServerStatus.DiscoveryPrefix
	if bc, err := recordBroker(cfg, os.Getenv, false); err == nil {
		base, disco = bc.BaseTopic, bc.DiscoveryPrefix
	}
	o := replay.Options{BaseTopic: base, DiscoveryPrefix: disco,
		StaleAfter: cfg.StaleAfter.Duration, Settle: cfg.SettleWindow.Duration, BootGrace: cfg.BootGrace.Duration, Tail: *tail}
	if *rulesFrom != "" {
		src, err := store.Open(*rulesFrom)
		if err != nil {
			return err
		}
		o.Rules, err = src.ListRules()
		if err == nil {
			o.Nodes, _, err = src.Load()
		}
		if err == nil {
			o.Links, err = src.Links()
		}
		src.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", *rulesFrom, err)
		}
	}
	if *mapFile != "" {
		if o.MapFile, err = os.ReadFile(*mapFile); err != nil {
			return err
		}
	}
	res, err := replay.Run(msgs, o)
	if err != nil {
		return err
	}
	if *jsonOut == "-" {
		return writeJSONTo(stdout, res)
	}
	res.Text(stdout, loc)
	if *jsonOut != "" {
		jf, err := os.Create(*jsonOut)
		if err != nil {
			return err
		}
		defer jf.Close()
		return writeJSONTo(jf, res)
	}
	return nil
}

// compare matches the n8n alerts of the same period against a replay.
//
//	panopticon compare -replay result.json -alerts n8n.csv [-tolerance 10m]
func compare(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	resPath := fs.String("replay", "", "JSON written by panopticon replay -json")
	alertsPath := fs.String("alerts", "", "CSV of n8n alerts: time, host, text")
	tol := fs.Duration("tolerance", 10*time.Minute, "largest time difference that still matches")
	tz := fs.String("tz", "UTC", "time zone of alert times without a zone, and of the printed times")
	asJSON := fs.Bool("json", false, "print JSON instead of text")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *resPath == "" || *alertsPath == "" {
		return errors.New("compare needs -replay and -alerts")
	}
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(*resPath)
	if err != nil {
		return err
	}
	var res replay.Result
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("%s: %w", *resPath, err)
	}
	af, err := os.Open(*alertsPath)
	if err != nil {
		return err
	}
	alerts, err := replay.ReadAlerts(af, loc)
	af.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", *alertsPath, err)
	}
	c := replay.Compare(res.Issues, alerts, *tol)
	if *asJSON {
		return writeJSONTo(stdout, c)
	}
	c.Text(stdout, loc)
	return nil
}

func writeJSONTo(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
