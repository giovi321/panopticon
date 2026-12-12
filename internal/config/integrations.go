package config

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// Integrations configures the integration instances (internal/integrations).
type Integrations struct {
	// SecretsDir is the folder of one-file-per-secret mounts; file:NAME
	// references read <secrets_dir>/integrations/NAME. Empty switches file:
	// references off.
	SecretsDir string `yaml:"secrets_dir"`
	// AllowNetworks is the old name of network.allow. The loader moves a
	// value found here to Network.Allow (see LoadFile) and leaves this empty.
	AllowNetworks []string `yaml:"allow_networks"`
	// Instances are declared here instead of in the UI; they are read-only
	// in Settings > Integrations.
	Instances []IntegrationInstance `yaml:"instances"`
}

// IntegrationInstance is one instance declared in the config file.
type IntegrationInstance struct {
	ID   string `yaml:"id"`
	Type string `yaml:"type"`
	Name string `yaml:"name"`
	// Enabled defaults to true.
	Enabled *bool          `yaml:"enabled"`
	Config  map[string]any `yaml:"config"`
}

// Network holds the one outbound policy every outgoing connection of
// integrations (and, later, AI targets) is checked against.
type Network struct {
	// Allow are the CIDRs, single addresses and host names Panopticon may
	// connect to. Empty means the private ranges (10/8, 172.16/12,
	// 192.168/16, fc00::/7), and so does a list of host names only (they add
	// to the private ranges); a list with an address range or a single
	// address replaces them. A host name allows the connections to that name
	// (model API providers are reached this way), but never to loopback,
	// link-local or this host's own addresses: those need an entry in the
	// instance's own allow_networks, or for an AI target an entry here that
	// names the single address.
	Allow []string `yaml:"allow"`
}

var allowHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

func (n *Network) validate() error {
	for _, a := range n.Allow {
		e := strings.TrimSpace(a)
		if _, err := netip.ParsePrefix(e); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(e); err == nil {
			continue
		}
		if !allowHost.MatchString(strings.TrimSuffix(e, ".")) || len(e) > 253 {
			return fmt.Errorf("network.allow: %q is not a CIDR like 198.51.100.0/24, an address or a host name like api.example.net", a)
		}
	}
	return nil
}

func (c *Integrations) validate() error {
	for i, in := range c.Instances {
		if in.ID == "" || in.Type == "" {
			return fmt.Errorf("integrations.instances[%d]: id and type are required", i)
		}
	}
	return nil
}
