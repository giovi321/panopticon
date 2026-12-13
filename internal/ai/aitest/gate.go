// Package aitest holds an SSH server that stands in for a runner host, for
// the tests of the packages that talk to one.
package aitest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Gate accepts one client key, records the command and stdin of each exec and
// answers with Reply.
type Gate struct {
	Addr string
	// Reply returns what the gate writes to stdout.
	Reply func(cmd string, stdin []byte) string
	// Stderr is written to the exec's stderr before the reply.
	Stderr string
	// Hang, when set, makes the gate wait on it after it read the request
	// and never answer.
	Hang chan struct{}

	mu    sync.Mutex
	cmds  []string
	stdin [][]byte
}

// Commands returns the commands received so far.
func (g *Gate) Commands() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.cmds...)
}

// Stdin returns the stdin of each exec received so far.
func (g *Gate) Stdin() [][]byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([][]byte(nil), g.stdin...)
}

// Fixture is a gate plus the client side material for it.
type Fixture struct {
	Gate    *Gate
	Host    string
	Port    int
	KeyPEM  string
	HostKey ssh.PublicKey
	// KnownHostsLine is the known_hosts line of the gate's host key.
	KnownHostsLine string
}

// Start runs a gate. extraHostKeys are offered next to its ed25519 host key.
func Start(t *testing.T, extraHostKeys ...ssh.Signer) *Fixture {
	t.Helper()
	_, cpriv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(cpriv, "")
	if err != nil {
		t.Fatal(err)
	}
	csigner, _ := ssh.NewSignerFromKey(cpriv)
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if string(k.Marshal()) == string(csigner.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unknown key")
	}}
	for _, k := range extraHostKeys {
		cfg.AddHostKey(k)
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	g := &Gate{Addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(c, cfg)
		}
	}()
	host, port, _ := net.SplitHostPort(g.Addr)
	p := 0
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return &Fixture{Gate: g, Host: host, Port: p, KeyPEM: string(pem.EncodeToMemory(block)), HostKey: hostSigner.PublicKey(),
		KnownHostsLine: knownhosts.Line([]string{g.Addr}, hostSigner.PublicKey())}
}

func (g *Gate) serve(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for r := range creqs {
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				var p struct{ Cmd string }
				ssh.Unmarshal(r.Payload, &p)
				r.Reply(true, nil)
				in, _ := io.ReadAll(ch)
				g.mu.Lock()
				g.cmds = append(g.cmds, p.Cmd)
				g.stdin = append(g.stdin, in)
				g.mu.Unlock()
				if g.Hang != nil {
					<-g.Hang
					return
				}
				if g.Stderr != "" {
					io.WriteString(ch.Stderr(), g.Stderr)
				}
				io.WriteString(ch, g.Reply(p.Cmd, in))
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
		}()
	}
}
