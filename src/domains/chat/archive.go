package chat

import "time"

type ArchiveQuery struct {
	ChatJID, MessageID, LabelID string
	Limit, Offset               int
}
type StoredPoll struct {
	ChatJID    string   `json:"chat_jid"`
	MessageID  string   `json:"message_id"`
	Question   string   `json:"question"`
	Options    []string `json:"options"`
	Selectable uint32   `json:"selectable_option_count"`
	Version    string   `json:"version"`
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
