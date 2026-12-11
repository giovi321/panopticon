package store

import (
	"encoding/json"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// PutReceipt stores a push receipt and deletes the instance's receipts
// beyond the newest keep, in one transaction.
func (s *Store) PutReceipt(r integrations.Receipt, keep int) error {
	w, err := json.Marshal(r.Waiting)
	if err != nil {
		return err
	}
	if r.Waiting == nil {
		w = []byte("[]")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO push_receipts (instance, at, sender, size, accepted, error, nodes, links, items, complete, waiting, waiting_n, preview)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Instance, ts(r.At), r.Sender, r.Size, b2i(r.Accepted), r.Error, r.Nodes, r.Links, r.Items, b2i(r.Complete), string(w), r.WaitingN, r.Preview); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM push_receipts WHERE instance = ? AND id NOT IN
		(SELECT id FROM push_receipts WHERE instance = ? ORDER BY id DESC LIMIT ?)`, r.Instance, r.Instance, keep); err != nil {
		return err
	}
	return tx.Commit()
}

// Receipts lists an instance's push receipts, newest first.
func (s *Store) Receipts(instance string, limit int) ([]integrations.Receipt, error) {
	rows, err := s.db.Query(`SELECT id, instance, at, sender, size, accepted, error, nodes, links, items, complete, waiting, waiting_n, preview
		FROM push_receipts WHERE instance = ? ORDER BY id DESC LIMIT ?`, instance, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []integrations.Receipt{}
	for rows.Next() {
		var r integrations.Receipt
		var at, waiting string
		var acc, comp int
		if err := rows.Scan(&r.ID, &r.Instance, &at, &r.Sender, &r.Size, &acc, &r.Error, &r.Nodes, &r.Links, &r.Items, &comp, &waiting, &r.WaitingN, &r.Preview); err != nil {
			return nil, err
		}
		r.At, r.Accepted, r.Complete = parseTS(at).In(time.UTC), acc != 0, comp != 0
		r.Truncated = r.Size > integrations.ReceiptPreview
		_ = json.Unmarshal([]byte(waiting), &r.Waiting)
		out = append(out, r)
	}
	return out, rows.Err()
}
