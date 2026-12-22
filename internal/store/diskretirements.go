package store

import (
	"database/sql"
	"time"
)

// DiskRetirement is a disk an admin marked removed: which disk, on which
// host, when and by whom, and the disk that replaced it. ReturnedAt is set
// when the disk reported again, which ends the retirement.
type DiskRetirement struct {
	ID        int64     `json:"id"`
	Node      string    `json:"node"`
	Component string    `json:"component"`
	Serial    string    `json:"serial"`
	Device    string    `json:"device"`
	Model     string    `json:"model,omitempty"`
	RetiredAt time.Time `json:"retiredAt"`
	RetiredBy string    `json:"retiredBy"`
	// ReplacedBy is the component of the replacement disk, empty when none
	// was named; its serial and device are kept as they were at retirement.
	ReplacedBy       string `json:"replacedBy,omitempty"`
	ReplacedBySerial string `json:"replacedBySerial,omitempty"`
	ReplacedByDevice string `json:"replacedByDevice,omitempty"`
	Note             string `json:"note,omitempty"`
	// LastSeen is the time of the disk's newest report before it was
	// retired; only a report newer than that ends the retirement.
	LastSeen   time.Time `json:"lastSeen,omitzero"`
	ReturnedAt time.Time `json:"returnedAt,omitzero"`
}

const diskRetirementCols = `id, node, component, serial, device, model, retired_at, retired_by,
	replaced_by, replaced_by_serial, replaced_by_device, note, last_seen, returned_at`

// PutDiskRetirement stores a new retirement and returns its id.
func (s *Store) PutDiskRetirement(r DiskRetirement) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO disk_retirements (node, component, serial, device, model, retired_at, retired_by,
		replaced_by, replaced_by_serial, replaced_by_device, note, last_seen, returned_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Node, r.Component, r.Serial, r.Device, r.Model, ts(r.RetiredAt), r.RetiredBy,
		r.ReplacedBy, r.ReplacedBySerial, r.ReplacedByDevice, r.Note, ts(r.LastSeen), ts(r.ReturnedAt))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DiskRetirements lists the retirements of a host, or of every host when
// node is empty, newest first.
func (s *Store) DiskRetirements(node string) ([]DiskRetirement, error) {
	q := `SELECT ` + diskRetirementCols + ` FROM disk_retirements`
	var args []any
	if node != "" {
		q += ` WHERE node = ?`
		args = append(args, node)
	}
	return s.scanDiskRetirements(q+` ORDER BY retired_at DESC, id DESC`, args...)
}

// ActiveDiskRetirements lists the retirements whose disk has not reported
// again, oldest first.
func (s *Store) ActiveDiskRetirements() ([]DiskRetirement, error) {
	return s.scanDiskRetirements(`SELECT ` + diskRetirementCols + ` FROM disk_retirements WHERE returned_at = '' ORDER BY id`)
}

// MarkDiskReturned ends a retirement: its disk reported again at at.
func (s *Store) MarkDiskReturned(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE disk_retirements SET returned_at = ? WHERE id = ? AND returned_at = ''`, ts(at), id)
	return err
}

func (s *Store) scanDiskRetirements(q string, args ...any) ([]DiskRetirement, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiskRetirement{}
	for rows.Next() {
		r, err := scanDiskRetirement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanDiskRetirement(rows *sql.Rows) (DiskRetirement, error) {
	var r DiskRetirement
	var at, last, back string
	err := rows.Scan(&r.ID, &r.Node, &r.Component, &r.Serial, &r.Device, &r.Model, &at, &r.RetiredBy,
		&r.ReplacedBy, &r.ReplacedBySerial, &r.ReplacedByDevice, &r.Note, &last, &back)
	r.RetiredAt, r.LastSeen, r.ReturnedAt = parseTS(at), parseTS(last), parseTS(back)
	return r, err
}
