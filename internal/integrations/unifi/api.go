package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// apiPath is where the Integration API sits on a UniFi OS console.
const apiPath = "/proxy/network/integration/v1"

// pageSize is the page size asked for; the API allows 200 at most.
const pageSize = 200

// maxPages bounds a listing, so a server that never ends it cannot loop the
// poll.
const maxPages = 500

// APIError is an answer other than 200.
type APIError struct {
	Path    string
	Status  int
	Message string
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("UniFi answered %d for %s", e.Status, e.Path)
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// get reads one JSON answer. Only GET is ever sent: the integration reads
// and never changes UniFi.
func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-KEY", c.key)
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
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		return &APIError{Path: path, Status: resp.StatusCode, Message: strings.TrimSpace(e.Message)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: not a UniFi answer: %v", path, err)
	}
	return nil
}

// pageOf is the paging envelope of the Integration API.
type pageOf[T any] struct {
	Offset     int `json:"offset"`
	Limit      int `json:"limit"`
	Count      int `json:"count"`
	TotalCount int `json:"totalCount"`
	Data       []T `json:"data"`
}

// listAll reads every page of a listing with offset and limit.
func listAll[T any](ctx context.Context, c *client, path string) ([]T, error) {
	var all []T
	offset := 0
	for range maxPages {
		var p pageOf[T]
		q := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(pageSize)}}
		if err := c.get(ctx, path, q, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Data...)
		offset += len(p.Data)
		if len(p.Data) == 0 || offset >= p.TotalCount {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s: more than %d pages", path, maxPages)
}

// countOf reads the totalCount of a listing without its rows.
func (c *client) countOf(ctx context.Context, path string) (int, error) {
	var p pageOf[json.RawMessage]
	if err := c.get(ctx, path, url.Values{"offset": {"0"}, "limit": {"1"}}, &p); err != nil {
		return 0, err
	}
	return p.TotalCount, nil
}

type appInfo struct {
	ApplicationVersion string `json:"applicationVersion"`
}

type site struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// deviceRow is one entry of a site's device list.
type deviceRow struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Model     string   `json:"model"`
	MAC       string   `json:"macAddress"`
	IP        string   `json:"ipAddress"`
	State     string   `json:"state"`
	Features  []string `json:"features"`
	FWVersion string   `json:"firmwareVersion"`
	FWUpdate  *bool    `json:"firmwareUpdatable"`
}

// deviceDetails is the answer of the device details endpoint: firmware and
// the uplink device.
type deviceDetails struct {
	FWVersion string `json:"firmwareVersion"`
	FWUpdate  *bool  `json:"firmwareUpdatable"`
	Uplink    *struct {
		DeviceID string `json:"deviceId"`
	} `json:"uplink"`
}

// deviceStats is the answer of the latest statistics endpoint.
type deviceStats struct {
	UptimeSec *float64 `json:"uptimeSec"`
	CPU       *float64 `json:"cpuUtilizationPct"`
	Mem       *float64 `json:"memoryUtilizationPct"`
}

func (c *client) info(ctx context.Context) (appInfo, error) {
	var out appInfo
	err := c.get(ctx, "/info", nil, &out)
	return out, err
}

func (c *client) sites(ctx context.Context) ([]site, error) {
	return listAll[site](ctx, c, "/sites")
}

func (c *client) devices(ctx context.Context, siteID string) ([]deviceRow, error) {
	return listAll[deviceRow](ctx, c, "/sites/"+url.PathEscape(siteID)+"/devices")
}

func (c *client) details(ctx context.Context, siteID, id string) (deviceDetails, error) {
	var out deviceDetails
	err := c.get(ctx, "/sites/"+url.PathEscape(siteID)+"/devices/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *client) stats(ctx context.Context, siteID, id string) (deviceStats, error) {
	var out deviceStats
	err := c.get(ctx, "/sites/"+url.PathEscape(siteID)+"/devices/"+url.PathEscape(id)+"/statistics/latest", nil, &out)
	return out, err
}

func (c *client) clients(ctx context.Context, siteID string) (int, error) {
	return c.countOf(ctx, "/sites/"+url.PathEscape(siteID)+"/clients")
}

var errNoKey = errors.New("the API key is empty: set the secret reference to an environment variable that holds the key")
