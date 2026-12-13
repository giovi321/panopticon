package brokerref

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	t.Cleanup(func() { SetCheck(nil) })
	if err := Check("x"); err != nil {
		t.Fatalf("no check set: %v", err)
	}
	SetCheck(func(id string) bool { return id == "main" })
	if err := Check(""); err != nil {
		t.Fatalf("empty id: %v", err)
	}
	if err := Check("main"); err != nil {
		t.Fatalf("known id: %v", err)
	}
	err := Check("gone")
	if err == nil || !strings.Contains(err.Error(), `broker "gone" is not an MQTT broker integration`) {
		t.Fatalf("got %v", err)
	}
}
