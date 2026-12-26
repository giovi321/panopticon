package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Probes configures Panopticon's own probes, run from the Panopticon host.
// There is no raw ICMP: the container runs as nonroot without NET_RAW, so a
// reachability probe is a TCP connect (default port 22).
type Probes struct {
	// FromMap probes every map node that has an address and no probe:none
	// tag with a TCP check on FromMapPort. A node that has an explicit check
	// below is left out.
	FromMap     bool          `yaml:"from_map"`
	FromMapPort int           `yaml:"from_map_port"`
	Defaults    ProbeDefaults `yaml:"defaults"`
	Concurrency int           `yaml:"concurrency"`
	Checks      []ProbeCheck  `yaml:"checks"`
	Groups      []ProbeGroup  `yaml:"groups"`
}

// ProbeDefaults are the timing values every check starts from.
type ProbeDefaults struct {
	Interval  Duration `yaml:"interval"`
	Timeout   Duration `yaml:"timeout"`
	DownAfter int      `yaml:"down_after"` // consecutive failures before down
	BackAfter int      `yaml:"back_after"` // consecutive successes before back up
}

// ProbeCheck is one explicit probe. Interval, Timeout, DownAfter and
// BackAfter fall back to the defaults when zero. After Load, Target of a tcp
// or tls check is host:port.
type ProbeCheck struct {
	ID           string   `yaml:"id"`
	Node         string   `yaml:"node"`
	Type         string   `yaml:"type"` // tcp, http or tls
	Target       string   `yaml:"target"`
	Interval     Duration `yaml:"interval"`
	Timeout      Duration `yaml:"timeout"`
	DownAfter    int      `yaml:"down_after"`
	BackAfter    int      `yaml:"back_after"`
	ExpectStatus int      `yaml:"expect_status"` // http, default 200
	Keyword      string   `yaml:"keyword"`       // http, must appear in the body
	Insecure     bool     `yaml:"insecure"`      // http, tls: skip certificate verification
	// AffectsNode says whether this check decides the node's availability.
	// Default: true for tcp, false for http and tls, so a failing web page
	// does not mark the host offline.
	AffectsNode *bool `yaml:"affects_node"`
}

// ProbeGroup marks a network node down when at least MinDown of its member
// hosts are down. Members default to the map nodes tagged group:<node>.
type ProbeGroup struct {
	Node    string   `yaml:"node"`
	MinDown int      `yaml:"min_down"`
	Members []string `yaml:"members"`
}

func (p *Probes) applyDefaults() {
	if p.FromMapPort == 0 {
		p.FromMapPort = 22
	}
	d := &p.Defaults
	if d.Interval.Duration == 0 {
		d.Interval.Duration = 60 * time.Second
	}
	if d.Timeout.Duration == 0 {
		d.Timeout.Duration = 5 * time.Second
	}
	if d.DownAfter == 0 {
		d.DownAfter = 2
	}
	if d.BackAfter == 0 {
		d.BackAfter = 2
	}
	if p.Concurrency == 0 {
		p.Concurrency = 16
	}
	for i := range p.Checks {
		p.Checks[i].applyDefaults(*d)
	}
	for i := range p.Groups {
		if p.Groups[i].MinDown == 0 {
			p.Groups[i].MinDown = 1
		}
	}
}

func (c *ProbeCheck) applyDefaults(d ProbeDefaults) {
	if c.Interval.Duration == 0 {
		c.Interval = d.Interval
	}
	if c.Timeout.Duration == 0 {
		c.Timeout = d.Timeout
	}
	if c.DownAfter == 0 {
		c.DownAfter = d.DownAfter
	}
	if c.BackAfter == 0 {
		c.BackAfter = d.BackAfter
	}
	if c.Type == "http" && c.ExpectStatus == 0 {
		c.ExpectStatus = 200
	}
}

// ValidateProbeCheck applies the defaults to one check, normalises its target
// and reports what the validation of the probes section would.
func ValidateProbeCheck(c *ProbeCheck, d ProbeDefaults) error {
	c.applyDefaults(d)
	if err := c.validate(); err != nil {
		return fmt.Errorf("check: %w", err)
	}
	return nil
}

// Enabled reports whether anything is configured to probe.
func (p Probes) Enabled() bool { return p.FromMap || len(p.Checks) > 0 || len(p.Groups) > 0 }

func validProbeID(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || r == '/' {
			return false
		}
	}
	return true
}

func (p *Probes) validate() error {
	d := p.Defaults
	if d.Interval.Duration < 5*time.Second {
		return fmt.Errorf("probes.defaults.interval: at least 5s")
	}
	if d.Timeout.Duration <= 0 || d.DownAfter < 1 || d.BackAfter < 1 {
		return fmt.Errorf("probes.defaults: timeout must be positive, down_after and back_after at least 1")
	}
	if p.FromMapPort < 1 || p.FromMapPort > 65535 {
		return fmt.Errorf("probes.from_map_port: %d is not a port", p.FromMapPort)
	}
	if p.Concurrency < 1 {
		return fmt.Errorf("probes.concurrency: at least 1")
	}
	seen := map[string]bool{}
	for i := range p.Checks {
		c := &p.Checks[i]
		where := fmt.Sprintf("probes.checks[%d]", i)
		// Only checks that passed are in seen, so an invalid one is never
		// reported as a duplicate.
		if seen[c.Node+"/"+c.ID] {
			return fmt.Errorf("%s: id %q appears twice for node %q", where, c.ID, c.Node)
		}
		if err := c.validate(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		seen[c.Node+"/"+c.ID] = true
	}
	gseen := map[string]bool{}
	for i, g := range p.Groups {
		if g.Node == "" || g.MinDown < 1 {
			return fmt.Errorf("probes.groups[%d]: node is required and min_down at least 1", i)
		}
		if gseen[g.Node] {
			return fmt.Errorf("probes.groups: node %q appears twice", g.Node)
		}
		gseen[g.Node] = true
	}
	return nil
}

// validate checks one check with its defaults applied and normalises its
// target. The errors carry no prefix; the callers add theirs.
func (c *ProbeCheck) validate() error {
	if !validProbeID(c.ID) || c.Node == "" {
		return fmt.Errorf("id (no spaces or slashes) and node are required")
	}
	if c.Interval.Duration < 5*time.Second {
		return fmt.Errorf("interval at least 5s")
	}
	if c.Timeout.Duration <= 0 || c.DownAfter < 1 || c.BackAfter < 1 {
		return fmt.Errorf("timeout must be positive, down_after and back_after at least 1")
	}
	switch c.Type {
	case "tcp":
		t, err := hostPort(c.Target, 22)
		if err != nil {
			return fmt.Errorf("target: %w", err)
		}
		c.Target = t
	case "tls":
		t := c.Target
		if strings.Contains(t, "://") {
			u, err := url.Parse(t)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" {
				return fmt.Errorf("tls target %q: use host[:port] or an https URL", t)
			}
			t = u.Host
		}
		t, err := hostPort(t, 443)
		if err != nil {
			return fmt.Errorf("target: %w", err)
		}
		c.Target = t
	case "http":
		u, err := url.Parse(c.Target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return fmt.Errorf("http target %q must be an http:// or https:// URL", c.Target)
		}
		if c.ExpectStatus < 100 || c.ExpectStatus > 599 {
			return fmt.Errorf("expect_status %d is not an HTTP status", c.ExpectStatus)
		}
	default:
		return fmt.Errorf("type %q is not valid; use tcp, http or tls", c.Type)
	}
	return nil
}

// hostPort returns host:port, adding defPort when the target has no port.
func hostPort(t string, defPort int) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" {
		return "", fmt.Errorf("is empty")
	}
	host, port, err := net.SplitHostPort(t)
	if err != nil {
		host, port = strings.Trim(t, "[]"), strconv.Itoa(defPort)
	}
	if host == "" {
		return "", fmt.Errorf("%q has no host", t)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q has no valid port", t)
	}
	return net.JoinHostPort(host, port), nil
}
