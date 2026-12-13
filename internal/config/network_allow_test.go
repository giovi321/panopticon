package config

import "testing"

func TestNetworkAllowAcceptsHosts(t *testing.T) {
	ok := Network{Allow: []string{"10.0.0.0/8", "127.0.0.1", "api.example.net", "Api.Example.net."}}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"https://api.example.net", "a b", "-x.example.net", "host:1"} {
		n := Network{Allow: []string{bad}}
		if err := n.validate(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
