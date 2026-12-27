package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"syscall"
)

// Class says whether the target answered a run, apart from whether the check
// passed. A check with expect_failure reads it instead of the verdict.
type Class string

const (
	NoAnswer   Class = "no_answer"   // the target did not answer
	Answered   Class = "answered"    // something at the target replied
	CannotTell Class = "cannot_tell" // the run says nothing about the target
)

// noAnswerErrnos are the ways a connection fails at the target or on the way
// to it. Windows reports its own numbers for them, which are no errno
// elsewhere.
var noAnswerErrnos = []syscall.Errno{
	syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ECONNABORTED,
	syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ETIMEDOUT,
	1225, 1231, 1232, // ERROR_CONNECTION_REFUSED, _NETWORK_UNREACHABLE, _HOST_UNREACHABLE
	10051, 10053, 10054, 10060, 10061, 10065, // WSAENETUNREACH to WSAEHOSTUNREACH
}

// closedIdle is what the HTTP transport says when the far end closed before it
// wrote the request. The error has no type and no exported value.
const closedIdle = "http: server closed idle connection"

// classify reads the error of a connection or request that got no reply. What
// it does not recognise is CannotTell, so that an unknown failure never reads
// as closed.
func classify(err error) Class {
	// A name that did not resolve, a timed out lookup included.
	var de *net.DNSError
	if errors.As(err, &de) {
		return CannotTell
	}
	var errno syscall.Errno
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.As(err, &errno) && slices.Contains(noAnswerErrnos, errno):
		return NoAnswer
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err.Error() == closedIdle {
		return NoAnswer
	}
	return CannotTell
}

// repliedTLS reports a failed handshake or request that shows the target
// replied: with a certificate that does not pass, with a TLS alert, or with
// something that is not TLS.
func repliedTLS(err error) bool {
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	// Conn is set when the first bytes from the far end were not a TLS record.
	var record tls.RecordHeaderError
	// An alert from the far end is a *net.OpError with this Op; AlertError is
	// what QUIC gives for it.
	var op *net.OpError
	var alert tls.AlertError
	return errors.Is(err, http.ErrSchemeMismatch) || // the same, when those bytes were HTTP
		errors.As(err, &verification) || errors.As(err, &authority) ||
		errors.As(err, &invalid) || errors.As(err, &hostname) ||
		errors.As(err, &record) && record.Conn != nil ||
		errors.As(err, &op) && op.Op == "remote error" || errors.As(err, &alert)
}

// classifyDNS reads the outcome of a lookup: records are an answer whether
// they match or not, a missing name or record is none, and any other failure
// is the resolver's.
func classifyDNS(answers int, err error) Class {
	switch {
	case answers > 0:
		return Answered
	case errors.Is(err, errNoSuchName), errors.Is(err, errEmptyAnswer):
		return NoAnswer
	}
	return CannotTell
}

// Healthy is the verdict of a run as the check reads it. With expectFailure it
// is healthy only when the target did not answer, and Raw keeps the run as it
// was. Applying it to its own result changes nothing.
func Healthy(r Result, expectFailure bool) Result {
	if !expectFailure || r.Raw != nil {
		return r
	}
	raw := r
	r.Raw = &raw
	switch r.Class {
	case NoAnswer:
		r.OK, r.Err = true, ""
	case Answered:
		r.OK, r.Err = false, "answered"
		if r.what != "" {
			r.Err += ": " + r.what
		}
	default:
		r.OK, r.Err = false, "cannot tell: "+r.Err
	}
	return r
}
