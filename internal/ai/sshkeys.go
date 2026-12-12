package ai

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Names of the stored secrets of a target.
const (
	APIKeySecret = "api_key"
	SSHKeySecret = "ssh_key"
)

// SecretName is the name of the stored secret of a target: ai.<id>.api_key or
// ai.<id>.ssh_key.
func SecretName(id, kind string) string { return "ai." + id + "." + kind }

// GenerateKey makes an ed25519 key pair for an ssh-agent target. private is
// the OpenSSH PEM text and public the one-line public key with comment.
func GenerateKey(comment string) (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	if comment != "" {
		line += " " + comment
	}
	return string(pem.EncodeToMemory(block)), line, nil
}

// ErrControlInCommand is returned for a command with a control character: it
// would end the authorized_keys line or add one.
var ErrControlInCommand = errors.New("the command must not contain control characters or line breaks")

// HasControl reports whether s has a control character (a line break, tab or
// NUL, among others).
func HasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

// AuthorizedKeysLine is the authorized_keys line that lets publicKey run only
// command: command="<command>",restrict <key>. publicKey is a one-line public
// key; its comment, if any, is kept. A command with a control character is
// refused.
func AuthorizedKeysLine(command, publicKey string) (string, error) {
	if HasControl(command) {
		return "", ErrControlInCommand
	}
	command = strings.TrimSpace(command)
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(command)
	return `command="` + esc + `",restrict ` + strings.TrimSpace(publicKey), nil
}

// Fingerprint is the SHA256 fingerprint of a public key given as an
// authorized_keys or known_hosts line, or as "type base64".
func Fingerprint(line string) (string, error) {
	key, err := parsePinned(strings.TrimSpace(line))
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(key), nil
}

// HostKey is a host key as the server presented it.
type HostKey struct {
	// Line is "type base64", the form stored as the pinned host key.
	Line        string
	Fingerprint string
}

var errHostKeySeen = errors.New("host key read")

// FetchHostKey connects to host:port and reads the host key the server
// presents, then closes the connection before any authentication.
func FetchHostKey(ctx context.Context, host string, port int) (HostKey, error) {
	if port == 0 {
		port = 22
	}
	var got ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User: "probe",
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got = k
			return errHostKeySeen
		},
		Timeout: 15 * time.Second,
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return HostKey{}, fmt.Errorf("cannot reach %s: %w", net.JoinHostPort(host, strconv.Itoa(port)), err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	_, _, _, err = ssh.NewClientConn(conn, net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if got == nil {
		if err == nil {
			err = errors.New("no host key")
		}
		return HostKey{}, fmt.Errorf("cannot read the host key: %w", err)
	}
	return HostKey{Line: got.Type() + " " + b64(got), Fingerprint: ssh.FingerprintSHA256(got)}, nil
}

func b64(k ssh.PublicKey) string {
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	_, rest, _ := strings.Cut(line, " ")
	return rest
}

// HostKeyFromKnownHosts picks the key of host:port from the text of a
// known_hosts file and returns it as "type base64". A file with one key line
// gives that key whatever its host field; with several, the line that names
// the host (plain, [host]:port or hashed) is taken.
func HostKeyFromKnownHosts(content, host string, port int) (string, error) {
	if port == 0 {
		port = 22
	}
	want := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	var all, match, revoked []ssh.PublicKey
	rest := []byte(content)
	for len(rest) > 0 {
		marker, hosts, key, _, r, err := ssh.ParseKnownHosts(rest)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", fmt.Errorf("known_hosts: %w", err)
		}
		rest = r
		if marker == "revoked" || marker == "@revoked" {
			revoked = append(revoked, key)
			continue
		}
		if marker != "" {
			continue
		}
		all = append(all, key)
		for _, h := range hosts {
			if strings.HasPrefix(h, "|1|") {
				if hashedHostMatches(h, want) {
					match = append(match, key)
				}
			} else if knownhosts.Normalize(h) == want {
				match = append(match, key)
			}
		}
	}
	pick := match
	if len(pick) == 0 && len(all) == 1 {
		pick = all
	}
	if len(pick) == 0 {
		return "", errors.New("known_hosts has no key for this host")
	}
	for _, r := range revoked {
		if bytes.Equal(r.Marshal(), pick[0].Marshal()) {
			return "", errors.New("known_hosts marks this host key as revoked")
		}
	}
	return pick[0].Type() + " " + b64(pick[0]), nil
}

// hashedHostMatches checks a hashed known_hosts host field (|1|salt|hash)
// against a normalised host name.
func hashedHostMatches(entry, normalised string) bool {
	parts := strings.Split(entry, "|")
	if len(parts) != 4 || parts[1] != "1" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(normalised))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)) == parts[3]
}
