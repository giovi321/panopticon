package integrations

import "time"

// ManagedUI marks who manages an instance: every instance is made and
// edited in Settings.
const ManagedUI = "ui"

// Record is one stored instance.
type Record struct {
	ID      string
	Type    string
	Name    string
	Enabled bool
	Config  Config
	// SecretHosts maps each secret field to the URL host it was saved with.
	SecretHosts   map[string]string
	SchemaVersion int
	ManagedBy     string
	// ScopedKeys puts the instance id in the item keys: "<type prefix>/<id>/"
	// instead of "<type prefix>/". Set once when the instance is created
	// (the first instance of a type writes plain keys, every later one
	// scoped keys) and never changed, so keys stay stable across renames and
	// deletions of other instances.
	ScopedKeys  bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastOKAt    time.Time
	LastError   string
	LastErrorAt time.Time
}

// Binding states.
const (
	BindProposed = "proposed"
	BindActive   = "active"
	BindIgnored  = "ignored"
	BindGone     = "gone"
)

// Proposal reasons.
const (
	ProposeNodeID  = "nodeid"
	ProposeName    = "name"
	ProposeAddress = "address"
	ProposeNew     = "new"
)

// Binding maps one external object of an instance to a node.
type Binding struct {
	Instance string `json:"-"`
	Ext      string `json:"ext"`
	// NodeID is the bound node; empty while proposed or ignored.
	NodeID  string `json:"node,omitempty"`
	State   string `json:"state"`
	ExtName string `json:"name"`
	ExtKind string `json:"kind,omitempty"`
	Scope   string `json:"scope,omitempty"`
	// ProposedNode and Proposal say what a proposed object would bind to,
	// and why.
	ProposedNode string    `json:"proposedNode,omitempty"`
	Proposal     string    `json:"proposal,omitempty"`
	FirstSeen    time.Time `json:"firstSeen"`
	LastSeen     time.Time `json:"lastSeen"`
	GoneSince    time.Time `json:"goneSince,omitzero"`
}

// Repo is what the integrations need from the store.
type Repo interface {
	Integrations() ([]Record, error)
	// PutIntegration inserts or replaces an instance; health columns and
	// ScopedKeys are kept on replace.
	PutIntegration(Record) error
	// DeleteIntegration removes an instance and its bindings.
	DeleteIntegration(id string) error
	SetIntegrationHealth(id string, lastOK time.Time, lastErr string, lastErrAt time.Time) error
	Bindings(instance string) ([]Binding, error)
	PutBinding(Binding) error
	DeleteBinding(instance, ext string) error
}
