package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func newGet(ctx context.Context, url, auth string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func decode(resp *http.Response, path string, out any) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		reason := strings.TrimSpace(resp.Status)
		if i := strings.Index(reason, " "); i >= 0 {
			reason = reason[i+1:]
		}
		// Proxmox puts the reason in the status line; the body is HTML or
		// JSON of no use here.
		return &APIError{Path: path, Status: resp.StatusCode, Reason: reason}
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("%s: not a Proxmox answer: %v", path, err)
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	return nil
}

// resource is one entry of /cluster/resources.
type resource struct {
	ID      string  `json:"id"`
	Type    string  `json:"type"`
	Node    string  `json:"node"`
	Name    string  `json:"name"`
	VMID    int     `json:"vmid"`
	Status  string  `json:"status"`
	CPU     float64 `json:"cpu"`
	Mem     float64 `json:"mem"`
	MaxMem  float64 `json:"maxmem"`
	Disk    float64 `json:"disk"`
	MaxDisk float64 `json:"maxdisk"`
	Uptime  float64 `json:"uptime"`
	// Template is 1 for a template.
	Template int    `json:"template"`
	Tags     string `json:"tags"`
	HAState  string `json:"hastate"`
	Lock     string `json:"lock"`
	Storage  string `json:"storage"`
}

func (c *client) resources(ctx context.Context) ([]resource, error) {
	var out []resource
	if err := c.get(ctx, "/api2/json/cluster/resources", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// clusterEntry is one entry of /cluster/status.
type clusterEntry struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Online  int    `json:"online"`
	Quorate int    `json:"quorate"`
}

func (c *client) clusterStatus(ctx context.Context) ([]clusterEntry, error) {
	var out []clusterEntry
	if err := c.get(ctx, "/api2/json/cluster/status", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// guestConf is what a guest's config holds that Panopticon uses: whether it
// starts on boot, and its disk entries.
type guestConf struct {
	Onboot  bool
	Disks   []GuestDisk
	HostPCI []string
}

// guestConfig reads a guest's config. An absent onboot option is 0, as in
// Proxmox.
func (c *client) guestConfig(ctx context.Context, node, typ string, vmid int) (guestConf, error) {
	var cfg map[string]json.RawMessage
	path := fmt.Sprintf("/api2/json/nodes/%s/%s/%d/config", url.PathEscape(node), typ, vmid)
	if err := c.get(ctx, path, &cfg); err != nil {
		return guestConf{}, err
	}
	var out guestConf
	switch strings.Trim(string(cfg["onboot"]), `" `) {
	case "1", "true":
		out.Onboot = true
	}
	out.Disks, out.HostPCI = parseGuestDisks(cfg)
	return out, nil
}
