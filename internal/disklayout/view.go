package disklayout

// Level is a severity word shown as a colour: "ok", "warning" or "critical".
type Level string

// Part is one partition in a disk row's partition strip.
type Part struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// Link ties a row to a monitored node. Node is empty when unmatched.
type Link struct {
	Node string `json:"node,omitempty"`
	Text string `json:"text"`
}

// Row is one line of a stack.
type Row struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"` // "sdc1", "mirror-0", "tank/media"
	Type       string   `json:"type"`  // payload type, shown as a word
	Depth      int      `json:"depth"`
	Disk       string   `json:"disk,omitempty"` // "Disk sdc" on a member partition or disk row
	Component  string   `json:"component,omitempty"`
	Size       *int64   `json:"size,omitempty"`
	Parts      []Part   `json:"parts,omitempty"` // disk rows: the partition strip
	UsedPct    *float64 `json:"usedPct,omitempty"`
	UsedLevel  Level    `json:"usedLevel,omitempty"`
	Errors     string   `json:"errors,omitempty"` // "cksum 12"
	Score      *int     `json:"score,omitempty"`
	ScoreLevel Level    `json:"scoreLevel,omitempty"`
	State      string   `json:"state,omitempty"` // "DEGRADED", "2/2 active", "FAULTED"
	StateLevel Level    `json:"stateLevel,omitempty"`
	Role       string   `json:"role,omitempty"` // "spare", "faulty", "cache", "log", "special"
	Mount      string   `json:"mount,omitempty"`
	ReadOnly   bool     `json:"readOnly,omitempty"`
	Links      []Link   `json:"links,omitempty"`
	Ref        bool     `json:"ref,omitempty"` // one-line reference: shown in full under another node
	// Virtual marks a disk row whose disk is virtual (QEMU, virtio, cloud
	// disk): nothing about it is monitored. A passed-through disk keeps its
	// own model and serial and stays physical.
	Virtual bool `json:"virtual,omitempty"`
}

// Stack is one group of devices built on each other, headed by an array,
// a pool, a logical volume group, a crypt device or a bare disk.
type Stack struct {
	ID         string   `json:"id"`   // id of the header device
	Kind       string   `json:"kind"` // "md", "zpool", "lvm", "crypt", "disk", "other"
	Attention  bool     `json:"attention"`
	Components []string `json:"components"`        // disk-*, raid-*, pool-* item components it covers
	Mounts     []string `json:"mounts"`            // fs item slugs it covers
	Rows       []Row    `json:"rows"`              // depth first; Rows[0] is the header
	Virtual    bool     `json:"virtual,omitempty"` // a bare disk stack whose disk is virtual
}
