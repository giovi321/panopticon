package integrations

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of the push inbox.
const (
	// ReceiptKeep is how many receipts an instance keeps; older ones are
	// deleted as new ones arrive.
	ReceiptKeep = 50
	// ReceiptPreview is how many bytes of a body are kept as the preview.
	ReceiptPreview = 2048
	// receiptError caps a stored error text.
	receiptError = 500
	// receiptWaiting caps the ext ids stored for a push.
	receiptWaiting = 20
)

// Receipt is one push an instance received, accepted or not. It holds no
// token and no header.
type Receipt struct {
	ID       int64     `json:"id"`
	Instance string    `json:"instance"`
	At       time.Time `json:"at"`
	// Sender is the name of the ingest sender whose token was used.
	Sender string `json:"sender"`
	// Size is the body size in bytes; Preview holds at most ReceiptPreview
	// of them and Truncated says it is cut.
	Size      int    `json:"size"`
	Preview   string `json:"preview"`
	Truncated bool   `json:"truncated,omitempty"`
	Accepted  bool   `json:"accepted"`
	// Error is why a push was rejected.
	Error    string `json:"error,omitempty"`
	Nodes    int    `json:"nodes"`
	Links    int    `json:"links"`
	Items    int    `json:"items"`
	Complete bool   `json:"complete,omitempty"`
	// Waiting lists (at most 20) ext ids that wait in the inbox; WaitingN
	// is how many there were.
	Waiting  []string `json:"waiting,omitempty"`
	WaitingN int      `json:"waitingCount"`
}

// ReceiptRepo is the optional part of the store that keeps receipts. A
// Repo that does not implement it records nothing.
type ReceiptRepo interface {
	// PutReceipt stores a receipt and deletes the instance's receipts
	// beyond the newest keep.
	PutReceipt(r Receipt, keep int) error
	// Receipts lists an instance's receipts, newest first.
	Receipts(instance string, limit int) ([]Receipt, error)
}

// previewOf cuts a body to ReceiptPreview bytes on a character boundary and
// makes it valid text.
func previewOf(body []byte) (string, bool) {
	cut := false
	if len(body) > ReceiptPreview {
		body, cut = body[:ReceiptPreview], true
		for len(body) > 0 && !utf8.Valid(body) {
			body = body[:len(body)-1]
		}
	}
	return strings.ToValidUTF8(string(body), "\uFFFD"), cut
}

// recordReceipt stores a receipt. preview builds the stored preview from the
// body (nil keeps the body as it is, cut); a type whose bodies may hold
// secrets passes a redacting one.
func (m *Manager) recordReceipt(id, sender string, body []byte, preview func([]byte) (string, bool), at time.Time, res PushResult, err error) {
	m.recordReceiptNote(id, sender, body, preview, at, res, err, "")
}

// recordReceiptNote is recordReceipt with a note that an accepted receipt
// keeps in its Error field (a rejected one keeps the error).
func (m *Manager) recordReceiptNote(id, sender string, body []byte, preview func([]byte) (string, bool), at time.Time, res PushResult, err error, note string) {
	rr, ok := m.repo.(ReceiptRepo)
	if !ok {
		return
	}
	rc := Receipt{Instance: id, At: at, Sender: sender, Size: len(body), Accepted: err == nil}
	if preview == nil {
		preview = previewOf
	}
	rc.Preview, rc.Truncated = preview(body)
	if err != nil {
		note = err.Error()
	}
	if note != "" {
		rc.Error = note
		if len(rc.Error) > receiptError {
			rc.Error = strings.ToValidUTF8(rc.Error[:receiptError], "") + "..."
		}
	}
	if err == nil {
		rc.Nodes, rc.Links, rc.Items, rc.Complete = res.Nodes, res.Links, res.Items, res.Complete
		rc.WaitingN = len(res.Waiting)
		rc.Waiting = res.Waiting
		if len(rc.Waiting) > receiptWaiting {
			rc.Waiting = rc.Waiting[:receiptWaiting]
		}
	}
	if perr := rr.PutReceipt(rc, ReceiptKeep); perr != nil {
		m.log.Warn("push receipt not stored", "instance", id, "err", perr)
	}
}

// Receipts lists the last pushes a push instance received, newest first.
func (m *Manager) Receipts(id string) ([]Receipt, error) {
	r, err := m.get(id)
	if err != nil {
		return nil, err
	}
	if r.typ.Manifest().Mode != ModePush {
		return nil, fmt.Errorf("%w: %s does not receive pushes", ErrInvalid, id)
	}
	rr, ok := m.repo.(ReceiptRepo)
	if !ok {
		return []Receipt{}, nil
	}
	out, err := rr.Receipts(id, ReceiptKeep)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Receipt{}
	}
	return out, nil
}
