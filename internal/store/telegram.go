package store

import (
	"database/sql"
	"errors"

	"github.com/giovi321/panopticon/internal/channels"
)

// What the Telegram adapter reads to build a message's buttons.
var _ channels.ActionStore = (*Store)(nil)

// NoticeData is the JSON data of a notice; empty for an unknown notice.
func (s *Store) NoticeData(noticeID int64) (string, error) {
	var data string
	err := s.db.QueryRow(`SELECT data FROM notices WHERE id = ?`, noticeID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return data, err
}
