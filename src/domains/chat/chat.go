package chat

import "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/pagination"

// Request and Response structures for chat operations

type ListChatsRequest struct {
	Limit    int    `json:"limit" query:"limit"`
	Offset   int    `json:"offset" query:"offset"`
	Search   string `json:"search" query:"search"`
	HasMedia bool   `json:"has_media" query:"has_media"`
	Archived *bool  `json:"archived" query:"archived"`
}

type ListChatsResponse struct {
	Data       []ChatInfo          `json:"data"`
	Pagination pagination.Metadata `json:"pagination"`
}

type GetChatMessagesRequest struct {
	StarredOnly, ForwardedOnly bool    `json:"-" form:"-" query:"-"`
	SenderJID                  string  `json:"-" query:"-" form:"-"`
	MessageType                string  `json:"-" query:"-" form:"-"`
	OldestFirst                bool    `json:"-" query:"-" form:"-"`
	AnchorID                   string  `json:"-" query:"-" form:"-"`
	Before, After              int     `json:"-" query:"-" form:"-"`
	AcrossChats                bool    `json:"-" query:"-" form:"-"`
	ChatJID                    string  `json:"chat_jid" uri:"chat_jid"`
	Limit                      int     `json:"limit" query:"limit"`
	Offset                     int     `json:"offset" query:"offset"`
	StartTime                  *string `json:"start_time" query:"start_time"`
	EndTime                    *string `json:"end_time" query:"end_time"`
	MediaOnly                  bool    `json:"media_only" query:"media_only"`
	IsFromMe                   *bool   `json:"is_from_me" query:"is_from_me"`
	Search                     string  `json:"search" query:"search"`
}

type GetChatMessagesResponse struct {
	Data       []MessageInfo       `json:"data"`
	Pagination pagination.Metadata `json:"pagination"`
	ChatInfo   ChatInfo            `json:"chat_info"`
}

// Pin Chat operations
type PinChatRequest struct {
	ChatJID string `json:"chat_jid" uri:"chat_jid"`
	Pinned  bool   `json:"pinned"`
}

type PinChatResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	ChatJID string `json:"chat_jid"`
	Pinned  bool   `json:"pinned"`
}

type ChatInfo struct {
	JID                 string `json:"jid"`
	Name                string `json:"name"`
	LastMessageTime     string `json:"last_message_time"`
	EphemeralExpiration uint32 `json:"ephemeral_expiration"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
	Archived            bool   `json:"archived"`
}

type MessageInfo struct {
	Starred           *bool          `json:"starred,omitempty"`
	Forwarded         *bool          `json:"forwarded,omitempty"`
	ID                string         `json:"id"`
	ChatJID           string         `json:"chat_jid"`
	SenderJID         string         `json:"sender_jid"`
	SenderDisplayName string         `json:"sender_display_name"`
	Content           string         `json:"content"`
	Timestamp         string         `json:"timestamp"`
	IsFromMe          bool           `json:"is_from_me"`
	MediaType         string         `json:"media_type"`
	Reactions         []ReactionInfo `json:"reactions,omitempty"`
	// CallMetadata is JSON when media_type is "call" (incoming call log).
	CallMetadata string `json:"call_metadata,omitempty"`
	// ContextMetadata is a JSON string containing replied_to_id when this message is a reply.
	ContextMetadata  string `json:"context_metadata,omitempty"`
	ReferralMetadata string `json:"referral_metadata,omitempty"`
	Filename         string `json:"filename"`
	URL              string `json:"url"`
	FileLength       uint64 `json:"file_length"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

// Disappearing Messages operations
type SetDisappearingTimerRequest struct {
	ChatJID      string `json:"chat_jid" uri:"chat_jid"`
	TimerSeconds uint32 `json:"timer_seconds"`
}

type SetDisappearingTimerResponse struct {
	Status       string `json:"status"`
	Message      string `json:"message"`
	ChatJID      string `json:"chat_jid"`
	TimerSeconds uint32 `json:"timer_seconds"`
}

// RequestChatHistory operations (on-demand history sync)
type HistoryGap struct {
	PreviousID   string `json:"previous_id"`
	PreviousTime string `json:"previous_time"`
	BeforeID     string `json:"before_message_id"`
	BeforeTime   string `json:"before_time"`
	Seconds      int64  `json:"seconds"`
}

type RequestChatHistoryRequest struct {
	Alternate bool   `json:"-" form:"-" query:"-"`
	BeforeID  string `json:"-"` // MCP-only explicit local anchor
	ChatJID   string `json:"chat_jid" uri:"chat_jid"`
	Count     int    `json:"count"`
}

type RequestChatHistoryResponse struct {
	Status          string `json:"status"`
	ChatJID         string `json:"chat_jid"`
	RequestedCount  int    `json:"requested_count"`
	AnchorMessageID string `json:"anchor_message_id"`
	AnchorTimestamp string `json:"anchor_timestamp"`
}

// Mark Chat As Read operations
type MarkChatAsReadRequest struct {
	ChatJID string `json:"chat_jid" uri:"chat_jid"`
	// Read is required: true marks the chat as read, false as unread. A
	// pointer, so a request without the field is rejected instead of marking
	// the chat as unread.
	Read *bool `json:"read"`
}

type MarkChatAsReadResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	ChatJID string `json:"chat_jid"`
	Read    bool   `json:"read"`
}

// Archive Chat operations
type ArchiveChatRequest struct {
	ChatJID  string `json:"chat_jid" uri:"chat_jid"`
	Archived bool   `json:"archived"`
}

type ArchiveChatResponse struct {
	Status   string `json:"status"`
	Message  string `json:"message"`
	ChatJID  string `json:"chat_jid"`
	Archived bool   `json:"archived"`
}

type DeleteChatRequest struct {
	ChatJID string `json:"chat_jid" uri:"chat_jid"`
}

type HistoryPlanEntry struct {
	HistoryCoverageResponse
	Name   string `json:"name"`
	Status string `json:"status"`
}
type HistoryPlanResponse struct {
	Data       []HistoryPlanEntry  `json:"data"`
	Ready      []string            `json:"ready_chat_jids"`
	Pagination pagination.Metadata `json:"pagination"`
}

type HistoryCoverageResponse struct {
	ChatJID    string `json:"chat_jid"`
	OldestID   string `json:"oldest_id,omitempty"`
	OldestTime string `json:"oldest_time,omitempty"`
	NewestID   string `json:"newest_id,omitempty"`
	NewestTime string `json:"newest_time,omitempty"`
	HasAnchor  bool   `json:"has_anchor"`
}

type MuteChatRequest struct {
	ChatJID string
	Muted   bool
	Seconds int
}

type BackfillRequest struct {
	ChatJIDs                       []string
	Count, MaxBatches, WaitSeconds int
}

type BackfillResult struct {
	ChatJID         string `json:"chat_jid"`
	Requests        int    `json:"requests_sent"`
	Status          string `json:"status"`
	InitialOldestID string `json:"initial_oldest_id,omitempty"`
	OldestID        string `json:"oldest_id,omitempty"`
	OldestTime      string `json:"oldest_time,omitempty"`
}
