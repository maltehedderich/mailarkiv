package search

import "encoding/json"

// The hello this server's search program sends. Both are built from the same
// repository, so anything else is the wrong program.
var wantHello = hello{Type: "hello", Protocol: 2, Tantivy: "0.27.0", SchemaVersion: schemaVersion}

type hello struct {
	Type          string `json:"type"`
	Protocol      int    `json:"protocol"`
	Tantivy       string `json:"tantivy"`
	SchemaVersion int    `json:"schema_version"`
}

// incoming is any frame from the search process: an answer, or a log record.
type incoming struct {
	Type   string          `json:"type"`
	ID     int64           `json:"id"`
	OK     json.RawMessage `json:"ok"`
	Error  string          `json:"error"`
	Cause  string          `json:"cause"`
	Level  string          `json:"level"`
	Target string          `json:"target"`
}

type openRequest struct {
	ID         int64  `json:"id"`
	Op         string `json:"op"`
	Generation int64  `json:"generation"`
	Create     bool   `json:"create"`
}

type indexRequest struct {
	ID         int64             `json:"id"`
	Op         string            `json:"op"`
	Generation int64             `json:"generation"`
	Documents  []json.RawMessage `json:"documents"`
	Remove     []int64           `json:"remove,omitempty"`
	Commit     bool              `json:"commit"`
}

// document is one message's index document. Empty lists are left out: the
// search process reads a missing list as empty and refuses null.
type document struct {
	ID              int64     `json:"id"`
	ListDate        int64     `json:"list_date"`
	FirstArchivedAt int64     `json:"first_archived_at"`
	HasAttachments  bool      `json:"has_attachments"`
	Subject         *string   `json:"subject,omitempty"`
	From            []address `json:"from,omitempty"`
	To              []address `json:"to,omitempty"`
	AttachmentNames []string  `json:"attachment_names,omitempty"`
	Text            []string  `json:"text,omitempty"`
}

type address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

type searchRequest struct {
	ID         int64  `json:"id"`
	Op         string `json:"op"`
	Generation int64  `json:"generation"`
	Words      string `json:"words"`
	From       string `json:"from"`
	To         string `json:"to"`
	Subject    string `json:"subject"`
	Attachment string `json:"attachment"`
	// Unix milliseconds, or null.
	ListDateFrom   *int64 `json:"list_date_from"`
	ListDateBefore *int64 `json:"list_date_before"`
	HasAttachments bool   `json:"has_attachments"`
	Offset         int    `json:"offset"`
	Limit          int    `json:"limit"`
	DeadlineMS     int64  `json:"deadline_ms"`
}

type searchAnswer struct {
	Total   int     `json:"total"`
	IDs     []int64 `json:"ids"`
	NoTerms bool    `json:"no_terms"`
}

type maintainRequest struct {
	ID         int64  `json:"id"`
	Op         string `json:"op"`
	Generation int64  `json:"generation"`
}

type maintainAnswer struct {
	Merges int `json:"merges"`
	Failed int `json:"failed"`
}

type closeRequest struct {
	ID         int64  `json:"id"`
	Op         string `json:"op"`
	Generation int64  `json:"generation"`
	Delete     bool   `json:"delete"`
}
