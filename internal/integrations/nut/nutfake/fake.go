// Package nutfake is a fake upsd for tests and the demo: a TCP listener
// that speaks the read side of the NUT network protocol.
package nutfake

import (
	"bufio"
	"net"
	"sort"
	"strings"
	"sync"
)

// UPS is one fake UPS.
type UPS struct {
	Desc string
	Vars map[string]string
	// Err, when set, is the ERR code LIST VAR answers (DATA-STALE).
	Err string
}

// Server is a fake upsd.
type Server struct {
	Addr string
	ln   net.Listener

	mu       sync.Mutex
	ups      map[string]*UPS
	user     string
	pass     string
	denyAll  bool
	received []string
	conns    int
	version  string
}

// New starts a server on a free loopback port.
func New() *Server {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	s := &Server{Addr: ln.Addr().String(), ln: ln, ups: map[string]*UPS{},
		version: "Network UPS Tools upsd 2.8.1 - https://www.networkupstools.org/"}
	go s.serve()
	return s
}

// SetVersion sets the answer to VER; empty makes VER an unknown command.
func (s *Server) SetVersion(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = v
}

// Version is the answer to VER.
func (s *Server) Version() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Close stops the listener.
func (s *Server) Close() { s.ln.Close() }

// SetUPS adds or replaces a UPS.
func (s *Server) SetUPS(name string, u UPS) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ups[name] = &u
}

// RemoveUPS removes a UPS.
func (s *Server) RemoveUPS(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ups, name)
}

// Require makes LIST commands need USERNAME and PASSWORD first.
func (s *Server) Require(user, pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user, s.pass = user, pass
}

// DenyAll makes every LIST answer ERR ACCESS-DENIED.
func (s *Server) DenyAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.denyAll = true
}

// Received lists every command line the server got, in order.
func (s *Server) Received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.received...)
}

// Conns is the number of connections accepted.
func (s *Server) Conns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns
}

func quote(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns++
		s.mu.Unlock()
		go s.handle(c)
	}
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
		v = strings.ReplaceAll(v, `\"`, `"`)
		v = strings.ReplaceAll(v, `\\`, `\`)
	}
	return v
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(l string) { c.Write([]byte(l + "\n")) }
	var gotUser, gotPass string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.received = append(s.received, line)
		user, pass, deny := s.user, s.pass, s.denyAll
		s.mu.Unlock()
		switch {
		case line == "LOGOUT":
			w("OK Goodbye")
			return
		case line == "VER":
			if v := s.Version(); v != "" {
				w(v)
			} else {
				w("ERR UNKNOWN-COMMAND")
			}
		case strings.HasPrefix(line, "USERNAME "):
			gotUser = unquote(line[9:])
			w("OK")
		case strings.HasPrefix(line, "PASSWORD "):
			gotPass = unquote(line[9:])
			w("OK")
		case strings.HasPrefix(line, "LIST "):
			if deny || (user != "" && (gotUser != user || gotPass != pass)) {
				w("ERR ACCESS-DENIED")
				continue
			}
			s.list(w, strings.TrimPrefix(line, "LIST "))
		default:
			w("ERR UNKNOWN-COMMAND")
		}
	}
}

func (s *Server) list(w func(string), what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case what == "UPS":
		w("BEGIN LIST UPS")
		names := make([]string, 0, len(s.ups))
		for n := range s.ups {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			w("UPS " + n + " " + quote(s.ups[n].Desc))
		}
		w("END LIST UPS")
	case strings.HasPrefix(what, "VAR "):
		name := strings.TrimPrefix(what, "VAR ")
		u, ok := s.ups[name]
		if !ok {
			w("ERR UNKNOWN-UPS")
			return
		}
		if u.Err != "" {
			w("ERR " + u.Err)
			return
		}
		w("BEGIN LIST VAR " + name)
		keys := make([]string, 0, len(u.Vars))
		for k := range u.Vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			w("VAR " + name + " " + k + " " + quote(u.Vars[k]))
		}
		w("END LIST VAR " + name)
	default:
		w("ERR INVALID-ARGUMENT")
	}
}

// Demo is a typical UPS: online, charging, with the usual variables.
func Demo(desc string) UPS {
	return UPS{Desc: desc, Vars: map[string]string{
		"ups.status": "OL CHRG", "battery.charge": "100", "battery.runtime": "1800", "ups.load": "23",
		"input.voltage": "230.4", "output.voltage": "230.0", "battery.voltage": "27.3",
		"device.model": "Smart-UPS 1500", "ups.firmware": "878.L4 .I", "device.mfr": "Example Power", "ups.temperature": "31.5",
	}}
}
