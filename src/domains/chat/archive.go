package chat

import "time"

type ArchiveQuery struct {
	ChatJID, MessageID, LabelID string
	Limit, Offset               int
}
type StoredPoll struct {
	Results    *PollResults `json:"results,omitempty"`
	ChatJID    string       `json:"chat_jid"`
	MessageID  string       `json:"message_id"`
	Question   string       `json:"question"`
	Options    []string     `json:"options"`
	Selectable uint32       `json:"selectable_option_count"`
	Version    string       `json:"version"`
}
type StoredEdit struct {
	EventID  string    `json:"event_id"`
	Editor   string    `json:"editor"`
	Before   string    `json:"previous_content"`
	After    string    `json:"new_content"`
	EditedAt time.Time `json:"edited_at"`
}
type ListObservation struct {
	ID         string `json:"label_id"`
	Name       string `json:"name,omitempty"`
	Color      int32  `json:"color,omitempty"`
	ChatJID    string `json:"chat_jid,omitempty"`
	MessageID  string `json:"message_id,omitempty"`
	Removed    bool   `json:"-"`
	ObservedMS int64  `json:"observed_ms"`
}

type MessageChange struct {
	ChangeKind  string `json:"change_kind"`
	Sequence    int64  `json:"sequence"`
	Operation   string `json:"operation"`
	ChatJID     string `json:"chat_jid"`
	MessageID   string `json:"message_id"`
	MessageTime string `json:"message_time"`
	RecordedMS  int64  `json:"recorded_ms"`
}
type ChangePage struct {
	Changes []MessageChange `json:"changes"`
	Next    string          `json:"next_checkpoint"`
	More    bool            `json:"has_more"`
}

type PollResults struct {
	Coverage string         `json:"coverage"`
	Counts   map[string]int `json:"counts"`
	Voters   []PollVoter    `json:"voters"`
}
type PollVoter struct {
	JID     string   `json:"jid"`
	Options []string `json:"options"`
	Unknown []string `json:"unknown_hashes,omitempty"`
}
