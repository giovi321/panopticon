package docker

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// An unreadable panopticon/containers payload is logged at warn, at most once
// per host every TopicWarnEvery, and a readable one still applies.
func TestTopicParseFailureWarnsRateLimited(t *testing.T) {
	r := newRig()
	var buf bytes.Buffer
	r.tr.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	warns := func() int { return strings.Count(buf.String(), "level=WARN") }

	bad := []byte(`{"v":2,"complete":true,"containers":[]}`)
	r.tr.Topic("nimbus", bad, true)
	if warns() != 1 || !strings.Contains(buf.String(), "host=nimbus") || !strings.Contains(buf.String(), "unknown version 2") {
		t.Fatalf("first failure: %s", buf.String())
	}
	r.c.advance(TopicWarnEvery - time.Second)
	r.tr.Topic("nimbus", []byte(`{"v":1,"containers":"x"}`), false)
	if warns() != 1 {
		t.Fatalf("warned again inside the window: %s", buf.String())
	}
	// Another host has its own limit.
	r.tr.Topic("pike", bad, false)
	if warns() != 2 {
		t.Fatalf("other host not warned: %s", buf.String())
	}
	r.c.advance(time.Second)
	r.tr.Topic("nimbus", bad, false)
	if warns() != 3 {
		t.Fatalf("not warned after the window: %s", buf.String())
	}
	if _, ok := r.tr.topicAt["nimbus"]; ok {
		t.Fatal("an unreadable payload counted as the topic")
	}

	// A good payload applies and is announced once.
	good := []byte(`{"v":1,"complete":true,"containers":[{"id":"a1","name":"web","image":"nginx","state":"running","health":"none","exit_code":0,"restart_policy":"always","restart_count":1,"oneoff":false}]}`)
	r.tr.Topic("nimbus", good, true)
	r.tr.Topic("nimbus", good, false)
	if n := strings.Count(buf.String(), "topic in use"); n != 1 {
		t.Fatalf("topic in use logged %d times: %s", n, buf.String())
	}
	if it, ok := itemOf(r.st, ContainerID("nimbus", "web"), KeyRestartCount); !ok || it.Num == nil || *it.Num != 1 {
		t.Fatalf("restart count %+v %v", it, ok)
	}
}
