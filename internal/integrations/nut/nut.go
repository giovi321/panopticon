// Package nut is the nut integration type: a Network UPS Tools server
// (upsd) read over its plain TCP protocol.
//
// One instance is one upsd. Each UPS it lists is a device node with the
// status flags, battery, load and voltage values as items. Panopticon only
// reads: LIST UPS and LIST VAR, never SET or INSTCMD. The protocol is
// spoken without TLS (STARTTLS is not used in this version), so the optional
// user name and password cross the network in clear text.
package nut

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "nut"

// DefaultPort of upsd.
const DefaultPort = 3493

type nutType struct{}

func init() { integrations.Register(nutType{}) }

func (nutType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "NUT UPS",
		Description:   "UPS units of a Network UPS Tools server (upsd): status, battery, load and voltages",
		Version:       "1.0",
		Docs:          "integrations/nut/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability},
		KeyPrefix:     "nut",
		SchemaVersion: 1,
		Interval:      30 * time.Second,
		AutoAdd:       true,
		Merge:         false,
		Icon:          "battery-charging",
	}
}

// Field keys.
const (
	fHost     = "host"
	fPort     = "port"
	fUser     = "username"
	fPass     = "password"
	fUPS      = "ups"
	fHostNode = "host_node"
	fTimeout  = "timeout"
)

const defaultTimeout = 10 * time.Second

func (nutType) Schema() integrations.Schema {
	return integrations.Schema{
		Fields: []integrations.Field{
			{Key: fHost, Label: "Host", Type: integrations.FieldString, Required: true, Placeholder: "host1.example.net",
				Help: "The machine that runs upsd. upsd must listen on an address Panopticon reaches (LISTEN in upsd.conf)"},
			{Key: fPort, Label: "Port", Type: integrations.FieldInt, Default: DefaultPort, Min: integrations.IntRef(1), Max: integrations.IntRef(65535)},
			{Key: fUser, Label: "User name", Type: integrations.FieldString, Group: "Login", Advanced: true,
				Help: "Optional. A read-only user of upsd.users; reading needs no login unless upsd restricts it"},
			{Key: fPass, Label: "Password", Type: integrations.FieldSecret, Group: "Login", Advanced: true, Placeholder: "env:PANOPTICON_INT_NUT_PASSWORD",
				Help: "Optional reference to the password. Sent in clear text: the protocol is used without TLS"},
			{Key: fUPS, Label: "UPS names", Type: integrations.FieldList, Advanced: true, Placeholder: "ups",
				Help: "The UPS names to read. Empty reads every UPS that upsd lists"},
			{Key: fHostNode, Label: "Host node", Type: integrations.FieldNode, Advanced: true, Placeholder: "host1",
				Help: "Optional node the UPS units hang under on the map, usually the machine the UPS is plugged into"},
			{Key: fTimeout, Label: "Timeout", Type: integrations.FieldDuration, Default: "10s", Advanced: true,
				Help: "For connecting and for each answer of upsd"},
		},
	}
}

func (nutType) Validate(cfg integrations.Config) error {
	host := strings.TrimSpace(cfg.String(fHost))
	if host == "" {
		return errors.New("the host is required")
	}
	if strings.ContainsAny(host, "/ \t\"") || strings.Contains(host, "://") {
		return errors.New("the host is a name or address without scheme or path (host1.example.net)")
	}
	if p := cfg.Int(fPort, DefaultPort); p < 1 || p > 65535 {
		return errors.New("the port must be between 1 and 65535")
	}
	if s := cfg.String(fTimeout); s != "" {
		d := cfg.Duration(fTimeout, 0)
		if d <= 0 || d > time.Minute {
			return errors.New("the timeout must be a duration between 1 s and 1 m, like 10s")
		}
	}
	for _, n := range cfg.Strings(fUPS) {
		if strings.TrimSpace(n) == "" || strings.ContainsAny(n, " \t\"\\") {
			return fmt.Errorf("UPS name %q: a UPS name has no spaces, quotes or backslashes", n)
		}
	}
	return nil
}

// target is what an instance reads.
type target struct {
	host    string
	addr    string
	user    string
	pass    string
	ups     []string
	hostRef string
	timeout time.Duration
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
}

func newTarget(cfg integrations.Config, env integrations.Env) (*target, error) {
	if env.Dial == nil {
		return nil, errors.New("no network access in this environment")
	}
	host := strings.TrimSpace(cfg.String(fHost))
	port := cfg.Int(fPort, DefaultPort)
	to := cfg.Duration(fTimeout, defaultTimeout)
	if to <= 0 {
		to = defaultTimeout
	}
	var names []string
	for _, n := range cfg.Strings(fUPS) {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return &target{host: host, addr: net.JoinHostPort(host, strconv.Itoa(port)), user: strings.TrimSpace(cfg.String(fUser)),
		pass: env.Secrets[fPass], ups: names, hostRef: strings.TrimSpace(cfg.String(fHostNode)), timeout: to, dial: env.Dial}, nil
}

// Describe says in words why talking to upsd failed. It never contains the
// password: nothing here includes it and the protocol errors do not echo it.
func Describe(addr string, err error) string {
	var se *ServerError
	var ne net.Error
	switch {
	case errors.Is(err, integrations.ErrRefused):
		return fmt.Sprintf("%s is not in network.allow, so Panopticon may not connect to it: %v. Add the host to network.allow, or its address to this instance's allow_networks.", addr, err)
	case errors.As(err, &se) && se.Code == "ACCESS-DENIED":
		return fmt.Sprintf("upsd at %s denied access (ERR ACCESS-DENIED): allow Panopticon's address in upsd.conf/upsd.users (ACL and ACCEPT) or check the user name and password.", addr)
	case errors.As(err, &se) && se.Code == "UNKNOWN-UPS":
		return fmt.Sprintf("upsd at %s does not know that UPS (ERR UNKNOWN-UPS): check the UPS name against upsc -l.", addr)
	case errors.As(err, &se) && (se.Code == "PASSWORD" || se.Code == "USERNAME" || se.Code == "INVALID-PASSWORD"):
		return fmt.Sprintf("upsd at %s refused the login (ERR %s): check the user name and password.", addr, se.Code)
	case errors.As(err, &se):
		return fmt.Sprintf("upsd at %s answered ERR %s.", addr, se.Code)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("upsd at %s did not answer in time.", addr)
	case strings.Contains(err.Error(), "refused"):
		return fmt.Sprintf("Connection to %s was refused: upsd is not running there, or it does not listen on that address (LISTEN in upsd.conf), or a firewall blocks the port.", addr)
	case errors.As(err, &ne) && ne.Timeout():
		return fmt.Sprintf("upsd at %s did not answer in time.", addr)
	}
	return fmt.Sprintf("Cannot read upsd at %s: %v.", addr, err)
}

// session connects and logs in.
func (t *target) session(ctx context.Context) (*conn, error) {
	s, err := dial(ctx, t.dial, t.addr, t.timeout)
	if err != nil {
		return nil, err
	}
	if err := s.login(t.user, t.pass); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (nutType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	t, err := newTarget(cfg, env)
	if err != nil {
		return integrations.TestResult{Summary: err.Error()}
	}
	s, err := t.session(ctx)
	if err != nil {
		return integrations.TestResult{Summary: Describe(t.addr, err)}
	}
	defer s.close()
	// The version of the server, not the firmware of a UPS.
	ver := s.serverVersion()
	rows, err := s.listUPS()
	if err != nil {
		return integrations.TestResult{Summary: Describe(t.addr, err)}
	}
	if len(rows) == 0 {
		return integrations.TestResult{Summary: fmt.Sprintf("upsd at %s answered but lists no UPS. Check ups.conf and that the driver is running.", t.addr)}
	}
	all := rows
	rows, missing := t.filter(rows)
	if len(missing) > 0 {
		return integrations.TestResult{Summary: fmt.Sprintf("upsd at %s does not list %s (ERR UNKNOWN-UPS). It lists: %s.", t.addr, strings.Join(missing, ", "), names(all))}
	}
	first := rows[0]
	sum := fmt.Sprintf("upsd at %s lists %d UPS: %s.", t.addr, len(rows), names(rows))
	vars, err := s.listVars(first.Name)
	var se *ServerError
	switch {
	case errors.As(err, &se) && (se.Code == "DATA-STALE" || se.Code == "DRIVER-NOT-CONNECTED"):
		sum += fmt.Sprintf(" %s is listed but its driver does not answer (ERR %s).", first.Name, se.Code)
		return integrations.TestResult{OK: true, Version: ver, Summary: sum, Counts: map[string]int{"ups": len(rows)}}
	case err != nil:
		return integrations.TestResult{Summary: Describe(t.addr, err)}
	}
	st := vars["ups.status"]
	if st == "" {
		st = "not reported"
	}
	sum += fmt.Sprintf(" %s status: %s.", first.Name, st)
	return integrations.TestResult{OK: true, Version: ver, Summary: sum,
		Counts: map[string]int{"ups": len(rows), "variables": len(vars)}}
}

func names(rows []upsRow) string {
	var n []string
	for _, r := range rows {
		n = append(n, r.Name)
	}
	return strings.Join(n, ", ")
}

// filter keeps the configured UPS names; with none configured it keeps all.
// missing are configured names upsd does not list.
func (t *target) filter(rows []upsRow) (kept []upsRow, missing []string) {
	if len(t.ups) == 0 {
		return rows, nil
	}
	have := map[string]upsRow{}
	for _, r := range rows {
		have[r.Name] = r
	}
	for _, n := range t.ups {
		if r, ok := have[n]; ok {
			kept = append(kept, r)
		} else {
			missing = append(missing, n)
		}
	}
	return kept, missing
}

func (nutType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	t, err := newTarget(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{env: env, t: t}, nil
}
