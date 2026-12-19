package syncthing

import (
	"strings"
	"testing"
)

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://st.example:8384":     "st.example",
		"http://10.0.0.5:8384/":       "10.0.0.5",
		"https://[fe80::1]:8384/rest": "fe80::1",
		"st.example":                  "st.example",
		"  st.example  ":              "st.example",
		"":                            "",
	} {
		if got := hostOf(in); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPeerNameFallsBackToShortLowercaseID(t *testing.T) {
	if got := peerName(deviceCfg{Name: "laptop", DeviceID: "ABCDEFGHIJ"}); got != "laptop" {
		t.Errorf("named device: %q", got)
	}
	if got := peerName(deviceCfg{DeviceID: "ABCDEFGHIJ"}); got != "device-abcdefg" {
		t.Errorf("unnamed device: %q", got)
	}
	if got := peerName(deviceCfg{DeviceID: "AB"}); got != "device-ab" {
		t.Errorf("short id: %q", got)
	}
}

func TestShortHashIsStableAndSixHex(t *testing.T) {
	a, b := shortHash("folder-one"), shortHash("folder-two")
	if len(a) != 6 || a == b || a != shortHash("folder-one") {
		t.Errorf("hashes %q %q", a, b)
	}
	for _, c := range a + b {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("hashes %q %q hold %q, which is not lowercase hex", a, b, c)
		}
	}
}
