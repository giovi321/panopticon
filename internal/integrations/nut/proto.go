package nut

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// ServerError is an "ERR <code>" answer of upsd.
type ServerError struct {
	Code string
	Text string
}

func (e *ServerError) Error() string {
	if e.Text != "" {
		return "upsd answered ERR " + e.Code + " " + e.Text
	}
	return "upsd answered ERR " + e.Code
}

// maxLines bounds one list answer, so a broken server cannot make a poll
// grow without end.
const maxLines = 4096

// conn is one upsd session: a line based protocol over plain TCP.
type conn struct {
	c  net.Conn
	r  *bufio.Reader
	to time.Duration
}

// dial opens a session through the guarded dial function.
func dial(ctx context.Context, d func(ctx context.Context, network, address string) (net.Conn, error), addr string, to time.Duration) (*conn, error) {
	dctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	c, err := d(dctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return &conn{c: c, r: bufio.NewReaderSize(c, 16<<10), to: to}, nil
}

func (s *conn) close() {
	// Best effort: upsd answers and closes the session on LOGOUT.
	if s.send("LOGOUT") == nil {
		_, _ = s.readLine()
	}
	_ = s.c.Close()
}

func (s *conn) send(line string) error {
	_ = s.c.SetWriteDeadline(time.Now().Add(s.to))
	_, err := s.c.Write([]byte(line + "\n"))
	return err
}

func (s *conn) readLine() (string, error) {
	_ = s.c.SetReadDeadline(time.Now().Add(s.to))
	line, err := s.r.ReadString('\n')
	if err != nil {
		if line == "" {
			return "", err
		}
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// asError turns "ERR CODE text" into a ServerError.
func asError(line string) error {
	if line == "ERR" || strings.HasPrefix(line, "ERR ") {
		f := strings.Fields(line)
		e := &ServerError{}
		if len(f) > 1 {
			e.Code = f[1]
		}
		if len(f) > 2 {
			e.Text = strings.Join(f[2:], " ")
		}
		return e
	}
	return nil
}

// command sends a line and expects "OK".
func (s *conn) command(line string) error {
	if err := s.send(line); err != nil {
		return err
	}
	ans, err := s.readLine()
	if err != nil {
		return err
	}
	if e := asError(ans); e != nil {
		return e
	}
	if ans != "OK" {
		return fmt.Errorf("unexpected answer %q", clip(ans))
	}
	return nil
}

// login sends USERNAME and PASSWORD, each only when set. The password is
// never part of an error.
func (s *conn) login(user, pass string) error {
	if user != "" {
		if err := s.command("USERNAME " + quote(user)); err != nil {
			return err
		}
	}
	if pass != "" {
		if err := s.command("PASSWORD " + quote(pass)); err != nil {
			return err
		}
	}
	return nil
}

// serverVersion asks upsd for its version with VER and returns the number
// from "Network UPS Tools upsd 2.8.1 - https://www.networkupstools.org/".
// It is empty when upsd does not answer VER or the text has no version.
func (s *conn) serverVersion() string {
	if err := s.send("VER"); err != nil {
		return ""
	}
	ans, err := s.readLine()
	if err != nil || asError(ans) != nil {
		return ""
	}
	return parseVER(ans)
}

// parseVER takes the version out of the free text of a VER answer.
func parseVER(ans string) string {
	f := strings.Fields(ans)
	for i, w := range f {
		if w == "upsd" && i+1 < len(f) && f[i+1] != "-" {
			return f[i+1]
		}
	}
	return ""
}

// list runs "LIST <what>" and returns the data lines between BEGIN and END.
func (s *conn) list(what string) ([][]string, error) {
	if err := s.send("LIST " + what); err != nil {
		return nil, err
	}
	first, err := s.readLine()
	if err != nil {
		return nil, err
	}
	if e := asError(first); e != nil {
		return nil, e
	}
	if !strings.HasPrefix(first, "BEGIN LIST ") {
		return nil, fmt.Errorf("unexpected answer %q", clip(first))
	}
	var rows [][]string
	for n := 0; n < maxLines; n++ {
		line, err := s.readLine()
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, "END LIST ") {
			return rows, nil
		}
		if e := asError(line); e != nil {
			return nil, e
		}
		f, err := splitLine(line)
		if err != nil {
			return nil, err
		}
		rows = append(rows, f)
	}
	return nil, errors.New("upsd sent more than 4096 lines in one list")
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

// quote wraps a value in double quotes, escaping \ and ".
func quote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// splitLine splits a protocol line into words. A word may be quoted with
// double quotes; inside them \" and \\ are escapes.
func splitLine(line string) ([]string, error) {
	var out []string
	i := 0
	for i < len(line) {
		switch c := line[i]; {
		case c == ' ' || c == '\t':
			i++
		case c == '"':
			i++
			var b strings.Builder
			closed := false
			for i < len(line) {
				ch := line[i]
				if ch == '\\' && i+1 < len(line) {
					b.WriteByte(line[i+1])
					i += 2
					continue
				}
				i++
				if ch == '"' {
					closed = true
					break
				}
				b.WriteByte(ch)
			}
			if !closed {
				return nil, fmt.Errorf("unterminated quote in %q", clip(line))
			}
			out = append(out, b.String())
		default:
			j := i
			for j < len(line) && line[j] != ' ' && line[j] != '\t' {
				j++
			}
			out = append(out, line[i:j])
			i = j
		}
	}
	return out, nil
}

// upsRow is one entry of LIST UPS.
type upsRow struct {
	Name string
	Desc string
}

func (s *conn) listUPS() ([]upsRow, error) {
	rows, err := s.list("UPS")
	if err != nil {
		return nil, err
	}
	var out []upsRow
	for _, f := range rows {
		if len(f) < 2 || f[0] != "UPS" {
			continue
		}
		r := upsRow{Name: f[1]}
		if len(f) > 2 {
			r.Desc = f[2]
		}
		out = append(out, r)
	}
	return out, nil
}

// listVars returns the variables of one UPS.
func (s *conn) listVars(ups string) (map[string]string, error) {
	rows, err := s.list("VAR " + ups)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for _, f := range rows {
		if len(f) < 4 || f[0] != "VAR" {
			continue
		}
		vars[f[2]] = f[3]
	}
	return vars, nil
}
