// Package proxmox is the proxmox integration type: a Proxmox VE node or
// cluster read through its API with a read-only token (role PVEAuditor).
//
// One poll reads /api2/json/cluster/resources and reports the PVE nodes
// (kind host), the qemu guests (kind vm) and the lxc guests (kind lxc), each
// guest running on its PVE node, with items for cpu, memory, disk, uptime
// and status. Storage is reported as items on the PVE node. Panopticon
// writes nothing to Proxmox.
package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "proxmox"

type pveType struct{}

func init() { integrations.Register(pveType{}) }

func (pveType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "Proxmox VE",
		Description:   "Nodes, virtual machines and containers of a Proxmox cluster, read with a PVEAuditor token",
		Version:       "1.0",
		Docs:          "integrations/proxmox/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability},
		KeyPrefix:     "pve",
		SchemaVersion: 1,
		Interval:      time.Minute,
		AutoAdd:       true,
		Merge:         true,
		Icon:          "server-cog",
	}
}

// Field keys.
const (
	fURL       = "url"
	fTokenID   = "token_id"
	fToken     = "token"
	fCA        = "tls_ca"
	fPin       = "tls_pin_sha256"
	fInsecure  = "tls_insecure"
	fTemplates = "include_templates"
	fStorage   = "storage"
	fIgnore    = "ignore_guests"
)

func (pveType) Schema() integrations.Schema {
	return integrations.Schema{
		URLField: fURL,
		Fields: []integrations.Field{
			{Key: fURL, Label: "Address", Type: integrations.FieldURL, Required: true, Schemes: []string{"https", "http"},
				Placeholder: "https://198.51.100.10:8006", Help: "Any node of the cluster; the API listens on port 8006"},
			{Key: fTokenID, Label: "API token id", Type: integrations.FieldString, Required: true, Placeholder: "panopticon@pve!monitor",
				Help: "user@realm!tokenname. Give the token the PVEAuditor role on path / with Propagate; tokens with privilege separation need the role on the token itself"},
			{Key: fToken, Label: "API token secret", Type: integrations.FieldSecret, Required: true,
				Help: "A reference to the token's secret on the Panopticon host"},
			{Key: fStorage, Label: "Report storage", Type: integrations.FieldBool, Default: true, Group: "Items", Advanced: true,
				Help: "Used share and active state of each storage as items on its PVE node"},
			{Key: fTemplates, Label: "Include templates", Type: integrations.FieldBool, Default: false, Group: "Items", Advanced: true,
				Help: "VM and container templates are skipped by default"},
			{Key: fIgnore, Label: "Ignore guests", Type: integrations.FieldList, Group: "Items", Advanced: true,
				Placeholder: "debian-*", Help: "Guest names or vmids to skip entirely, with * and ? wildcards (debian-*, 9*). Write a vmid as text. A guest that was known and is now ignored is treated as gone"},
			{Key: fCA, Label: "CA certificate", Type: integrations.FieldSecret, Group: "TLS", Advanced: true,
				Help: "A PEM file in secrets_dir/integrations, for an internal CA"},
			{Key: fPin, Label: "Pinned certificate SHA-256", Type: integrations.FieldString, Group: "TLS", Advanced: true,
				Placeholder: "hex of the leaf certificate", Help: "For the self-signed certificate Proxmox ships with; only the pin is checked"},
			{Key: fInsecure, Label: "Do not verify TLS", Type: integrations.FieldBool, Default: false, Group: "TLS", Advanced: true,
				Help: "Shown as a warning. Prefer a CA or a pin"},
		},
	}
}

var tokenID = regexp.MustCompile(`^[^@!\s]+@[A-Za-z0-9._-]+![A-Za-z0-9._-]+$`)

func (pveType) Validate(cfg integrations.Config) error {
	if !tokenID.MatchString(cfg.String(fTokenID)) {
		return fmt.Errorf("config.%s: use user@realm!tokenname, for example panopticon@pve!monitor", fTokenID)
	}
	for _, pat := range cfg.Strings(fIgnore) {
		if _, err := path.Match(pat, ""); err != nil {
			return fmt.Errorf("config.%s: %q is not a valid pattern", fIgnore, pat)
		}
	}
	if pin := normPin(cfg.String(fPin)); pin != "" {
		if b, err := hex.DecodeString(pin); err != nil || len(b) != sha256.Size {
			return fmt.Errorf("config.%s: 64 hex digits, colons allowed", fPin)
		}
	}
	return nil
}

func normPin(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

// client is the Proxmox API client of one instance.
type client struct {
	base   string
	auth   string
	http   *http.Client
	secret string
}

func newClient(cfg integrations.Config, env integrations.Env) (*client, error) {
	o := integrations.TLSOptions{Insecure: cfg.Bool(fInsecure), PinSHA256: normPin(cfg.String(fPin))}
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
	secret := env.Secrets[fToken]
	return &client{
		base:   strings.TrimRight(cfg.String(fURL), "/"),
		auth:   "PVEAPIToken=" + cfg.String(fTokenID) + "=" + secret,
		http:   hc,
		secret: secret,
	}, nil
}

// APIError is an answer other than 200.
type APIError struct {
	Path   string
	Status int
	Reason string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Proxmox answered %d for %s: %s", e.Status, e.Path, e.Reason)
}

func (c *client) get(ctx context.Context, path string, out any) error {
	req, err := newGet(ctx, c.base+path, c.auth)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decode(resp, path, out)
}

// explain turns an error into a sentence with the fix.
func explain(err error) string {
	var ae *APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		return "Proxmox refused the API token. Check the token id (user@realm!name) and that the secret is the one shown when the token was created."
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden:
		return "The token is accepted but may not read " + ae.Path + ". Give the token the PVEAuditor role on path / with Propagate; a token with privilege separation needs the role on the token itself, not only on its user."
	case errors.As(err, &ae):
		return err.Error() + "."
	case errors.Is(err, integrations.ErrRefused):
		return err.Error() + "."
	case strings.Contains(err.Error(), "does not match the pinned"):
		return "The certificate does not match the pinned SHA-256. If Proxmox got a new certificate, pin the new fingerprint."
	case strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "x509"):
		return "Panopticon does not trust the Proxmox certificate (" + err.Error() + "). Set a CA certificate or pin the SHA-256 fingerprint of the certificate in Proxmox under Node > Certificates."
	}
	return "Proxmox did not answer: " + err.Error() + ". Check the address and that Panopticon can reach port 8006."
}

func (pveType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	c, err := newClient(cfg, env)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: err.Error()}
	}
	var ver struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/api2/json/version", &ver); err != nil {
		return integrations.TestResult{OK: false, Summary: explain(err)}
	}
	res, err := c.resources(ctx)
	if err != nil {
		return integrations.TestResult{OK: false, Version: ver.Version, Summary: explain(err)}
	}
	var nodes, qemu, lxc, offline, templates int
	for _, r := range res {
		switch r.Type {
		case "node":
			nodes++
			if r.Status != "online" {
				offline++
			}
		case "qemu", "lxc":
			if r.Template != 0 {
				templates++
				continue
			}
			if r.Type == "qemu" {
				qemu++
			} else {
				lxc++
			}
		}
	}
	if nodes == 0 {
		return integrations.TestResult{OK: false, Version: ver.Version, Summary: "Proxmox VE " + ver.Version +
			" answered but the token sees no nodes. Give the token the PVEAuditor role on path / with Propagate; a token with privilege separation needs the role on the token itself, not only on its user."}
	}
	sum := fmt.Sprintf("Proxmox VE %s answered with %d nodes, %d virtual machines and %d containers.", ver.Version, nodes, qemu, lxc)
	if offline > 0 {
		sum += fmt.Sprintf(" %d node(s) report offline.", offline)
	}
	return integrations.TestResult{OK: true, Version: ver.Version, Summary: sum,
		Counts: map[string]int{"nodes": nodes, "vms": qemu, "containers": lxc, "templates": templates}}
}

func (pveType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	c, err := newClient(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{env: env, c: c, storage: cfg.Bool(fStorage), templates: cfg.Bool(fTemplates), ignore: cfg.Strings(fIgnore),
		ips: map[string]string{}, onboot: map[string]onbootEntry{}, warned: map[string]bool{}}, nil
}
