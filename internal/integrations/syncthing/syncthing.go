// Package syncthing is the syncthing integration type: one Syncthing daemon
// read through its REST API with the API key of its GUI.
//
// The daemon is one node of kind service. Its folders and its peers are
// items on that node, not nodes, so the map stays clean. Panopticon only
// reads: no request other than GET is ever sent.
package syncthing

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
const ID = "syncthing"

type syncthingType struct{}

func init() { integrations.Register(syncthingType{}) }

func (syncthingType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "Syncthing",
		Description:   "A Syncthing daemon: folder state, errors and last received file, peer connection and completion, read with the API key of its GUI",
		Version:       "1.0",
		Docs:          "integrations/syncthing/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability},
		KeyPrefix:     "syncthing",
		SchemaVersion: 1,
		Interval:      time.Minute,
		AutoAdd:       true,
		Merge:         false,
		Icon:          "refresh-cw",
	}
}

// Field keys.
const (
	fURL      = "url"
	fKey      = "api_key"
	fHost     = "host_node"
	fTimeout  = "timeout"
	fCA       = "tls_ca"
	fPin      = "tls_pin_sha256"
	fInsecure = "tls_insecure"
)

// defaultTimeout is the time one request may take.
const defaultTimeout = 15 * time.Second

func (syncthingType) Schema() integrations.Schema {
	return integrations.Schema{
		URLField: fURL,
		Fields: []integrations.Field{
			{Key: fURL, Label: "Address", Type: integrations.FieldURL, Required: true, Schemes: []string{"https", "http"},
				Placeholder: "http://host1:8384", Help: "The GUI and REST address of the daemon"},
			{Key: fKey, Label: "API key", Type: integrations.FieldSecret, Required: true, Placeholder: "env:PANOPTICON_INT_SYNCTHING_KEY",
				Help: "A reference to the key on the Panopticon host. Find the key in the Syncthing GUI under Actions > Settings > General > API Key"},
			{Key: fHost, Label: "Host node", Type: integrations.FieldNode, Placeholder: "host1",
				Help: "The map node the daemon runs on; the daemon is drawn as running on it"},
			{Key: fTimeout, Label: "Request timeout", Type: integrations.FieldDuration, Default: "15s", Advanced: true,
				Help: "Time one request to the daemon may take, between 1 s and 2 min"},
			{Key: fCA, Label: "CA certificate", Type: integrations.FieldSecret, Group: "TLS", Advanced: true,
				Help: "A PEM file in secrets_dir/integrations, for a reverse proxy or GUI with a certificate from an internal CA"},
			{Key: fPin, Label: "Pinned certificate SHA-256", Type: integrations.FieldString, Group: "TLS", Advanced: true,
				Placeholder: "hex of the leaf certificate", Help: "For the self-signed certificate of the Syncthing GUI, which has no IP address in it; only the pin is checked"},
			{Key: fInsecure, Label: "Do not verify TLS", Type: integrations.FieldBool, Default: false, Group: "TLS", Advanced: true,
				Help: "Shown as a warning. Prefer a CA or a pin"},
		},
	}
}

func (syncthingType) Validate(cfg integrations.Config) error {
	if raw, _ := cfg[fTimeout].(string); raw != "" {
		d := cfg.Duration(fTimeout, 0)
		if d < time.Second || d > 2*time.Minute {
			return fmt.Errorf("%s: %q is not a duration between 1s and 2m", fTimeout, raw)
		}
	}
	return integrations.CheckPin(fPin, cfg.String(fPin))
}

// client is the REST client of one instance.
type client struct {
	base    string
	key     string
	http    *http.Client
	timeout time.Duration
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
	return &client{base: strings.TrimRight(cfg.String(fURL), "/"), key: key, http: hc,
		timeout: cfg.Duration(fTimeout, defaultTimeout)}, nil
}

// explain turns an error into a sentence with the fix. The key is never in
// the text.
func explain(host string, err error) string {
	var ae *APIError
	switch {
	case errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden):
		return fmt.Sprintf("Syncthing at %s refused the API key (HTTP %d). Copy the key from the Syncthing GUI under Actions > Settings > General > API Key and check that the secret reference holds it.", host, ae.Status)
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		return fmt.Sprintf("Syncthing at %s answered 404 for %s: check that the address is the GUI address of a Syncthing daemon.", host, ae.Path)
	case errors.As(err, &ae):
		return fmt.Sprintf("Syncthing at %s answered %d for %s.", host, ae.Status, ae.Path)
	case errors.Is(err, integrations.ErrRefused):
		return fmt.Sprintf("%s is not in network.allow, so Panopticon may not connect to it: %v. Add the host to network.allow, or its address to this instance's allow_networks.", host, err)
	case strings.Contains(err.Error(), "does not match the pinned"):
		return fmt.Sprintf("The certificate of Syncthing at %s does not match the pinned SHA-256. If the certificate changed, pin the new fingerprint.", host)
	case strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "x509"):
		return fmt.Sprintf("Panopticon does not trust the certificate of Syncthing at %s (%v). Set a CA certificate (tls_ca), or pin the SHA-256 of the certificate (tls_pin_sha256); the self-signed GUI certificate of Syncthing has no IP address, so reaching it by IP needs the pin.", host, err)
	case errors.Is(err, errNoKey):
		return err.Error() + "."
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("Syncthing at %s did not answer in time.", host)
	}
	return fmt.Sprintf("Cannot reach Syncthing at %s: %v.", host, err)
}

func (syncthingType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	host := hostOf(cfg.String(fURL))
	c, err := newClient(cfg, env)
	if err != nil {
		return integrations.TestResult{Summary: explain(host, err)}
	}
	ok, err := c.health(ctx)
	if err != nil {
		return integrations.TestResult{Summary: explain(host, err)}
	}
	if !ok {
		return integrations.TestResult{Summary: fmt.Sprintf("Syncthing at %s did not report status OK on its health endpoint.", host)}
	}
	// The health endpoint needs no key, so the key is proven by the next call.
	st, err := c.status(ctx)
	if err != nil {
		return integrations.TestResult{Summary: explain(host, err)}
	}
	ver, _ := c.version(ctx)
	folders, err := c.folders(ctx)
	if err != nil {
		return integrations.TestResult{Version: ver, Summary: explain(host, err)}
	}
	devs, err := c.devices(ctx)
	if err != nil {
		return integrations.TestResult{Version: ver, Summary: explain(host, err)}
	}
	peers := 0
	for _, d := range devs {
		if d.DeviceID != st.MyID {
			peers++
		}
	}
	return integrations.TestResult{OK: true, Version: ver,
		Summary: fmt.Sprintf("Syncthing %s at %s answered with %d folder(s) and %d peer(s).", ver, host, len(folders), peers),
		Counts:  map[string]int{"folders": len(folders), "peers": peers}}
}

func (syncthingType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	c, err := newClient(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{env: env, c: c, host: hostOf(cfg.String(fURL)), hostNode: cfg.String(fHost)}, nil
}
