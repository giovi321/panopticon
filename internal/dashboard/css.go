package dashboard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Card and dashboard CSS (decision 50). The browser scopes a card's CSS to
// the card with @scope, so a rule cannot reach the shell or another card;
// the Content-Security-Policy stops any external load. CheckCSS refuses,
// rather than strips, what could break out of the scope or load from
// elsewhere, so what is saved is what the owner typed:
//
//   - more than max bytes
//   - an unclosed comment or string, a "}" that closes more than was opened,
//     or a "{" left open (either would end the @scope block early or late)
//   - "</style" and the "<!--" / "-->" markers
//   - backslash escapes, which could spell a refused word another way
//   - @import, @charset and @namespace
//   - expression(, javascript:, vbscript:, behavior: and -moz-binding
//   - url( to anything but a path on this server ("/x", "./x", "x", not
//     "//host") or a data:image/ URI; image-set( and src(, whose strings
//     are URLs
//
// The checks run on the text with comments removed, so a comment cannot
// hide a word, and they ignore case.

var (
	refusedAt    = regexp.MustCompile(`@(import|charset|namespace)\b`)
	refusedWords = []string{"expression(", "javascript:", "vbscript:", "behavior:", "behaviour:", "-moz-binding"}
	urlCall      = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)`)
	urlOpen      = regexp.MustCompile(`url\(`)
	scheme       = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
	stringURLFns = regexp.MustCompile(`(^|[^a-z0-9-])(-webkit-)?(image-set|src)\(`)
)

// CheckCSS returns nil when css is allowed, or an error that says what is
// refused.
func CheckCSS(css string, max int) error {
	if len(css) > max {
		return fmt.Errorf("%d bytes; at most %d", len(css), max)
	}
	if css == "" {
		return nil
	}
	if strings.ContainsRune(css, '\\') {
		return errors.New("backslash escapes are not allowed")
	}
	lower := strings.ToLower(css)
	for _, w := range []string{"</style", "<!--", "-->"} {
		if strings.Contains(lower, w) {
			return fmt.Errorf("%q is not allowed", w)
		}
	}
	plain, err := stripComments(lower)
	if err != nil {
		return err
	}
	if err := checkBraces(plain); err != nil {
		return err
	}
	if m := refusedAt.FindString(plain); m != "" {
		return fmt.Errorf("%s is not allowed", m)
	}
	for _, w := range refusedWords {
		if strings.Contains(plain, w) {
			return fmt.Errorf("%q is not allowed", w)
		}
	}
	if m := stringURLFns.FindStringSubmatch(plain); m != nil {
		return fmt.Errorf("%s%s() is not allowed; use url() with a path on this server", m[2], m[3])
	}
	calls := urlCall.FindAllStringSubmatch(plain, -1)
	if len(calls) != len(urlOpen.FindAllStringIndex(plain, -1)) {
		return errors.New("url( must hold one quoted or plain address and a closing )")
	}
	for _, c := range calls {
		target := c[1] + c[2] + c[3]
		if !localURL(target) {
			return fmt.Errorf("url(%s) points outside this server; only paths on this server and data:image/ are allowed", target)
		}
	}
	return nil
}

// localURL is true for a path on this server or an inline image.
func localURL(u string) bool {
	u = strings.TrimSpace(u)
	switch {
	case u == "":
		return false
	case strings.HasPrefix(u, "data:image/"):
		return true
	case strings.HasPrefix(u, "//"):
		return false
	case scheme.MatchString(u):
		return false
	}
	return true
}

// stripComments removes /* */ comments outside strings and checks that
// strings and comments are closed.
func stripComments(s string) (string, error) {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == quote {
				quote = 0
			} else if c == '\n' {
				return "", errors.New("a string runs past the end of its line")
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return "", errors.New("a comment is not closed")
			}
			b.WriteByte(' ')
			i += end + 3
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
		}
		b.WriteByte(c)
	}
	if quote != 0 {
		return "", errors.New("a string is not closed")
	}
	return b.String(), nil
}

// checkBraces checks that every { is closed and no } closes more than was
// opened, outside strings. Parentheses and brackets are checked too.
func checkBraces(s string) error {
	depth := map[byte]int{}
	pair := map[byte]byte{'}': '{', ')': '(', ']': '['}
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '{', '(', '[':
			depth[c]++
		case '}', ')', ']':
			o := pair[c]
			if depth[o] == 0 {
				return fmt.Errorf("%q closes more than was opened", string(c))
			}
			depth[o]--
		}
	}
	for _, o := range []byte{'{', '(', '['} {
		if depth[o] != 0 {
			return fmt.Errorf("%q is not closed", string(o))
		}
	}
	return nil
}
