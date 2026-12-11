package disklayout

import "time"

// Left is an array member that dropped out and has not been resolved.
type Left struct {
	Array  string    `json:"array"`  // item component: "raid-md0" or "pool-tank/mirror-0"
	Member string    `json:"member"` // stable key, see Task 10
	Label  string    `json:"label"`  // kernel name at the time it left, "sdb1"
	Since  time.Time `json:"since"`
}

// Record is the stored layout state of one node.
type Record struct {
	Node           string
	Payload        []byte
	ReceivedAt     time.Time
	Complete       bool
	LastComplete   []byte // nil when none
	LastCompleteAt time.Time
	Left           []Left
}

// Repo persists one Record per node.
type Repo interface {
	Layouts() ([]Record, error)
	PutLayout(Record) error // insert or replace by node
	DeleteLayout(node string) error
}
