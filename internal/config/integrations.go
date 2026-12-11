package config

import (
	"fmt"
	"net/netip"
)

// Integrations configures the integration instances (internal/integrations).
type Integrations struct {
	// SecretsDir is the folder of one-file-per-secret mounts; file:NAME
	// references read <secrets_dir>/integrations/NAME. Empty switches file:
	// references off.
	SecretsDir string `yaml:"secrets_dir"`
	// AllowNetworks are the CIDRs every instance may reach. Unset means the
	// private ranges (10/8, 172.16/12, 192.168/16, fc00::/7). Loopback,
	// link-local and this host's own addresses need an entry in the
	// instance's own allow_networks.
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

func (c *Integrations) validate() error {
	for _, n := range c.AllowNetworks {
		if _, err := netip.ParsePrefix(n); err != nil {
			return fmt.Errorf("integrations.allow_networks: %q is not a CIDR like 198.51.100.0/24", n)
		}
	}
	for i, in := range c.Instances {
		if in.ID == "" || in.Type == "" {
			return fmt.Errorf("integrations.instances[%d]: id and type are required", i)
		}
	}
	return nil
}
