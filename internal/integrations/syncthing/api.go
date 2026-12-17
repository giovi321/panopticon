package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIError is an answer other than 200.
type APIError struct {
	Path   string
	Status int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Syncthing answered %d for %s", e.Status, e.Path)
}

// get reads one JSON answer. Only GET is ever sent: the integration reads
// and never changes Syncthing. Every request has its own timeout. The key
// is only ever put in the request header, never in an error.
func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &APIError{Path: path, Status: resp.StatusCode}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: not a Syncthing answer: %v", path, err)
	}
	return nil
}

type folderCfg struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Paused  bool   `json:"paused"`
	Devices []struct {
		DeviceID string `json:"deviceID"`
	} `json:"devices"`
}

type deviceCfg struct {
	DeviceID string `json:"deviceID"`
	Name     string `json:"name"`
	Paused   bool   `json:"paused"`
}

type dbStatus struct {
	State      string `json:"state"`
	NeedFiles  int    `json:"needFiles"`
	NeedBytes  int64  `json:"needBytes"`
	Errors     int    `json:"errors"`
	PullErrors int    `json:"pullErrors"`
}

type folderStats struct {
	LastScan time.Time `json:"lastScan"`
	LastFile struct {
		At       time.Time `json:"at"`
		Filename string    `json:"filename"`
		Deleted  bool      `json:"deleted"`
	} `json:"lastFile"`
}

type deviceStats struct {
	LastSeen time.Time `json:"lastSeen"`
}

type sysStatus struct {
	MyID   string  `json:"myID"`
	Uptime float64 `json:"uptime"`
}

// health reads /rest/noauth/health; ok is true for {"status":"OK"}.
func (c *client) health(ctx context.Context) (bool, error) {
	var out struct {
		Status string `json:"status"`
	}
	if err := c.get(ctx, "/rest/noauth/health", nil, &out); err != nil {
		return false, err
	}
	return out.Status == "OK", nil
}

func (c *client) status(ctx context.Context) (sysStatus, error) {
	var out sysStatus
	err := c.get(ctx, "/rest/system/status", nil, &out)
	if err == nil && out.MyID == "" {
		err = errors.New("/rest/system/status: no myID in the answer")
	}
	return out, err
}

func (c *client) version(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	err := c.get(ctx, "/rest/system/version", nil, &out)
	return out.Version, err
}

// errorCount counts the messages of /rest/system/error.
func (c *client) errorCount(ctx context.Context) (int, error) {
	var out struct {
		Errors []json.RawMessage `json:"errors"`
	}
	err := c.get(ctx, "/rest/system/error", nil, &out)
	return len(out.Errors), err
}

func (c *client) folders(ctx context.Context) ([]folderCfg, error) {
	var out []folderCfg
	err := c.get(ctx, "/rest/config/folders", nil, &out)
	return out, err
}

func (c *client) devices(ctx context.Context) ([]deviceCfg, error) {
	var out []deviceCfg
	err := c.get(ctx, "/rest/config/devices", nil, &out)
	return out, err
}

func (c *client) dbStatus(ctx context.Context, folder string) (dbStatus, error) {
	var out dbStatus
	err := c.get(ctx, "/rest/db/status", url.Values{"folder": {folder}}, &out)
	return out, err
}

func (c *client) folderErrorCount(ctx context.Context, folder string) (int, error) {
	var out struct {
		Errors []json.RawMessage `json:"errors"`
	}
	err := c.get(ctx, "/rest/folder/errors", url.Values{"folder": {folder}}, &out)
	return len(out.Errors), err
}

func (c *client) folderStats(ctx context.Context) (map[string]folderStats, error) {
	out := map[string]folderStats{}
	err := c.get(ctx, "/rest/stats/folder", nil, &out)
	return out, err
}

func (c *client) deviceStats(ctx context.Context) (map[string]deviceStats, error) {
	out := map[string]deviceStats{}
	err := c.get(ctx, "/rest/stats/device", nil, &out)
	return out, err
}

// connections reads which devices are connected.
func (c *client) connections(ctx context.Context) (map[string]bool, error) {
	var out struct {
		Connections map[string]struct {
			Connected bool `json:"connected"`
		} `json:"connections"`
	}
	err := c.get(ctx, "/rest/system/connections", nil, &out)
	m := map[string]bool{}
	for id, v := range out.Connections {
		m[id] = v.Connected
	}
	return m, err
}

// completion reads how much of what a remote device shares it has, in
// percent, across the folders shared with it.
func (c *client) completion(ctx context.Context, device string) (float64, error) {
	var out struct {
		Completion float64 `json:"completion"`
	}
	err := c.get(ctx, "/rest/db/completion", url.Values{"device": {device}}, &out)
	return out.Completion, err
}

var errNoKey = errors.New("the API key is empty: set the secret reference to an environment variable that holds the key")

// hostOf is the host name of the configured address, for names.
func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return strings.TrimSpace(raw)
}
