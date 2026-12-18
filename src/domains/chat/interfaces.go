package chat

import (
	"context"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/pagination"
)

// IChatUsecase defines the interface for chat-related operations
type IChatUsecase interface {
	WaitMessages(context.Context, []string, string, int, bool) (ChangePage, error)
	RepairHistory(context.Context, RepairRequest) ([]RepairResult, error)
	PruneGroups(context.Context, PruneRequest) ([]PruneResult, error)
	PurgeLocal(context.Context, string, string, bool) (string, error)
	SaveContact(context.Context, SaveContactRequest) (string, error)
	ResolveRecipient(context.Context, string, int, int) (pagination.Page[Recipient], error)
	MessageChanges(ctx context.Context, since string, limit, wait int) (ChangePage, error)
	StoredPolls(context.Context, ArchiveQuery) ([]StoredPoll, error)
	StoredEdits(context.Context, ArchiveQuery) ([]StoredEdit, error)
	ObservedLists(context.Context, ArchiveQuery) ([]ListObservation, error)
	ChangeContactLabel(context.Context, LabelRequest) error
	ContactLabels(context.Context, LabelQuery) (pagination.Page[ContactLabel], error)
	BackfillHistory(context.Context, BackfillRequest) ([]BackfillResult, error)
	HistoryPlan(context.Context, ListChatsRequest) (HistoryPlanResponse, error)
	HistoryGaps(ctx context.Context, jid string, seconds, limit, offset int) ([]HistoryGap, error)
	HistoryCoverage(ctx context.Context, chatJID string) (HistoryCoverageResponse, error)
	MuteChat(ctx context.Context, request MuteChatRequest) error
	ListChats(ctx context.Context, request ListChatsRequest) (response ListChatsResponse, err error)
	GetChatMessages(ctx context.Context, request GetChatMessagesRequest) (response GetChatMessagesResponse, err error)
	PinChat(ctx context.Context, request PinChatRequest) (response PinChatResponse, err error)
	SetDisappearingTimer(ctx context.Context, request SetDisappearingTimerRequest) (response SetDisappearingTimerResponse, err error)
	DeleteChat(ctx context.Context, request DeleteChatRequest) error
	ArchiveChat(ctx context.Context, request ArchiveChatRequest) (response ArchiveChatResponse, err error)
	// MarkChatAsRead sets the chat-level read/unread flag, like "Mark as
	// unread" in WhatsApp. It sends no read receipts.
	MarkChatAsRead(ctx context.Context, request MarkChatAsReadRequest) (response MarkChatAsReadResponse, err error)
	// RequestChatHistory asks the phone (via an on-demand history sync request)
	// for older messages of a chat, anchored at the oldest message currently
	// stored for that chat.
	RequestChatHistory(ctx context.Context, request RequestChatHistoryRequest) (response RequestChatHistoryResponse, err error)
}
