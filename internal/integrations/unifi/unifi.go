// Package unifi is the unifi integration type: a UniFi OS console (a
// UDM-Pro, for example) read through the official local UniFi Network
// Integration API with an API key.
//
// One poll reads the sites, each site's adopted devices (gateways, switches
// and access points), each device's details (firmware, uplink device) and,
// for a device that is online, its latest statistics, plus the number of
// clients of each site. Panopticon only reads: no request other than GET is
// ever sent, and the device and port actions of the API are not used.
package unifi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "unifi"

type unifiType struct{}

func init() { integrations.Register(unifiType{}) }

func (unifiType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "UniFi Network",
		Description:   "Gateways, switches and access points of a UniFi OS console, read with an API key of the Integration API",
		Version:       "1.0",
		Docs:          "integrations/unifi/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability},
		KeyPrefix:     "unifi",
		SchemaVersion: 1,
		Interval:      time.Minute,
		AutoAdd:       true,
		Merge:         true,
		Icon:          "network",
	}
}

// Field keys.
const (
	fURL      = "url"
	fKey      = "api_key"
	fCA       = "tls_ca"
	fPin      = "tls_pin_sha256"
	fInsecure = "tls_insecure"
)

func (unifiType) Schema() integrations.Schema {
	return integrations.Schema{
		URLField: fURL,
		Fields: []integrations.Field{
			{Key: fURL, Label: "Address", Type: integrations.FieldURL, Required: true, Schemes: []string{"https", "http"},
				Placeholder: "https://<console address>", Help: "The UniFi OS console (UDM, UDM-Pro, Cloud Gateway); the API is served on port 443 under /proxy/network"},
			{Key: fKey, Label: "API key", Type: integrations.FieldSecret, Required: true, Placeholder: "env:PANOPTICON_INT_UNIFI_KEY",
				Help: "A reference to the key on the Panopticon host. Create the key in UniFi Network under Settings > Control Plane > Integrations"},
			{Key: fCA, Label: "CA certificate", Type: integrations.FieldSecret, Group: "TLS", Advanced: true,
				Help: "A PEM file in secrets_dir/integrations, for an internal CA"},
			{Key: fPin, Label: "Pinned certificate SHA-256", Type: integrations.FieldString, Group: "TLS", Advanced: true,
				Placeholder: "AA:BB:CC:... (64 hex digits)",
				Help:        "For the self-signed certificate a UniFi console ships with; only the pin is checked. Read it with: openssl s_client -connect <host>:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256. Colons and case do not matter"},
			{Key: fInsecure, Label: "Do not verify TLS", Type: integrations.FieldBool, Default: false, Group: "TLS", Advanced: true,
				Help: "Shown as a warning. Prefer a CA or a pin"},
		},
	}
}

func (unifiType) Validate(cfg integrations.Config) error {
	return integrations.CheckPin(fPin, cfg.String(fPin))
}

// client is the Integration API client of one instance.
type client struct {
	base string
	key  string
	http *http.Client
}

func newClient(cfg integrations.Config, env integrations.Env) (*client, error) {
	o := integrations.TLSOptions{Insecure: cfg.Bool(fInsecure), PinSHA256: integrations.NormalizePin(cfg.String(fPin))}
	if ca := env.Secrets[fCA]; ca != "" {
		o.CAPEM = []byte(ca)
	}
	if _, err := o.Config(); err != nil {
		return nil, err
	}
	hc := env.HTTP
	if env.NewHTTP != nil {
		hc = env.NewHTTP(o)
	}
	if hc == nil {
		return nil, errors.New("no HTTP client")
	}
	key := strings.TrimSpace(env.Secrets[fKey])
	if key == "" {
		return nil, errNoKey
	}
	return &client{base: strings.TrimRight(cfg.String(fURL), "/") + apiPath, key: key, http: hc}, nil
}

// explain turns an error into a sentence with the fix.
func explain(err error) string {
	var ae *APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		return "UniFi refused the API key. Create a key in UniFi Network under Settings > Control Plane > Integrations and check that the secret reference holds it."
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden:
		return "The key is accepted but may not read " + ae.Path + "."
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		return "UniFi answered 404 for " + ae.Path + ". The address must be a UniFi OS console whose Network application has the Integration API; a UniFi Network application on its own host serves it without /proxy/network and is not supported."
	case errors.As(err, &ae):
		return err.Error() + "."
	case errors.Is(err, integrations.ErrRefused):
		return err.Error() + "."
	case errors.Is(err, errNoKey):
		return err.Error() + "."
	case strings.Contains(err.Error(), "does not match the pinned"):
		return "The certificate does not match the pinned SHA-256. If the console got a new certificate, pin the new fingerprint."
	case strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "x509"):
		return "Panopticon does not trust the UniFi certificate (" + err.Error() + "). Set a CA certificate or pin the SHA-256 fingerprint of the console's certificate."
	}
	return "UniFi did not answer: " + err.Error() + ". Check the address and that Panopticon can reach port 443."
}

func (unifiType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	c, err := newClient(cfg, env)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: explain(err)}
	}
	info, err := c.info(ctx)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: explain(err)}
	}
	sites, err := c.sites(ctx)
	if err != nil {
		return integrations.TestResult{OK: false, Version: info.ApplicationVersion, Summary: explain(err)}
	}
	if len(sites) == 0 {
		return integrations.TestResult{OK: false, Version: info.ApplicationVersion, Summary: "UniFi Network " + info.ApplicationVersion +
			" answered but the key sees no site."}
	}
	var devices, gateways, switches, aps, offline, clients int
	for _, s := range sites {
		rows, err := c.devices(ctx, s.ID)
		if err != nil {
			return integrations.TestResult{OK: false, Version: info.ApplicationVersion, Summary: explain(err)}
		}
		for _, d := range rows {
			devices++
			r := roles(d.Features)
			for _, x := range r {
				switch x {
				case "gateway":
					gateways++
				case "switch":
					switches++
				case "ap":
					aps++
				}
			}
			if up, known := availability(d.State); known && !up {
				offline++
			}
		}
		n, err := c.clients(ctx, s.ID)
		if err != nil {
			return integrations.TestResult{OK: false, Version: info.ApplicationVersion, Summary: explain(err)}
		}
		clients += n
	}
	sum := fmt.Sprintf("UniFi Network %s answered with %d site(s), %d devices (%d gateway, %d switch, %d access point roles) and %d clients.",
		info.ApplicationVersion, len(sites), devices, gateways, switches, aps, clients)
	if offline > 0 {
		sum += fmt.Sprintf(" %d device(s) report offline.", offline)
	}
	return integrations.TestResult{OK: true, Version: info.ApplicationVersion, Summary: sum,
		Counts: map[string]int{"sites": len(sites), "devices": devices, "gateways": gateways, "switches": switches, "accessPoints": aps, "clients": clients}}
}

func (unifiType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	c, err := newClient(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{env: env, c: c}, nil
}
