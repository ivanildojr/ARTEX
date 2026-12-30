package notify

// Snapshot is the contract of the notification_events.snapshot JSONB column. The writer is the db layer's
// finding persistence transaction; the readers are the server layer's delivery engine and filter matching. It is defined in this package because it is
// the payload of the "notification domain": db only serializes it and does not understand the fields.
//
// Why store finding fields redundantly instead of querying at render time: a finding can later be renamed, re-rated or change status,
// and the push should reflect the conclusion **at the moment it happened**: querying later would give the dangerous
// misleading "later changed to low". It also means fan-out and rendering need no JOIN of findings/tasks/assets.
type Snapshot struct {
	// Event type: finding_created / finding_status_changed
	Kind      string  `json:"kind"`
	FindingID int64   `json:"finding_id"`
	TaskID    int64   `json:"task_id"`
	VulnClass string  `json:"vulnclass"`
	Name      string  `json:"name"`
	Severity  string  `json:"severity"`
	Summary   string  `json:"summary"`
	AssetIDs  []int64 `json:"asset_ids"`
	// non-empty only when kind=finding_status_changed.
	FromStatus string `json:"from_status,omitempty"`
	ToStatus   string `json:"to_status,omitempty"`
}

// Item is one finding waiting to be pushed, for channels to render.
type Item struct {
	FindingID int64
	Name      string
	VulnClass string
	Severity  string
	Summary   string
	// Assets are the resolved asset display names (domain/IP etc.). Filled by the server layer:——
	// this package does not touch the database and cannot get names.
	Assets []string
	// DetailURL is the back link to the finding detail; empty means public_base_url is not configured and it is omitted when rendering.
	DetailURL string
	// for status change events only; when both are non-empty rendered as "Pending → Fixed".
	FromStatus string
	ToStatus   string
}

// IsStatusChange reports whether this item is a status change event.
func (i Item) IsStatusChange() bool { return i.FromStatus != "" || i.ToStatus != "" }

// Title returns the display title of the item: the human-given name first, then the finding type vulnclass,
// and a placeholder when both are empty: never output an empty title.
func (i Item) Title() string {
	if i.Name != "" {
		return i.Name
	}
	if i.VulnClass != "" {
		return i.VulnClass
	}
	return "(unnamed vulnerability)"
}

// Message is the complete content of one channel send.
type Message struct {
	// Length 1 for a single push; a whole batch for a digest push.
	// An empty slice is illegal; the caller must guarantee at least one item.
	Items []Item
	// Batch=true renders as a digest message (different title, with time window and count).
	Batch bool
	// WindowMinutes is the digest period (minutes), used in the "last N minutes" text only when Batch=true.
	// Deliberately passed explicitly from config rather than computed with time.Since at render time: rendering stays deterministic and testable.
	WindowMinutes int
	// HomeURL is the platform dashboard URL (global public_base_url); empty means no dashboard link.
	HomeURL string
}
