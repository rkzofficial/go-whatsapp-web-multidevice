package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	domainCall "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/call"
	domainChat "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/pagination"
	domainUser "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/user"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	mcpg "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type contactLister interface {
	MyListContacts(context.Context, pagination.Request) (domainUser.MyListContactsResponse, error)
}

type ChatHandler struct {
	calls       domainCall.ICallUsecase
	chatService domainChat.IChatUsecase
	userService contactLister
	resolver    deviceResolver
}

func InitMcpChat(chatService domainChat.IChatUsecase, userService contactLister, resolver deviceResolver) *ChatHandler {
	return &ChatHandler{chatService: chatService, userService: userService, resolver: resolver}
}

func (h *ChatHandler) AddChatTools(mcpServer *server.MCPServer) {
	tool := mcpg.NewTool("whatsapp_chat",
		mcpg.WithDescription("Query and manage WhatsApp chats and contacts: message_checkpoint (current archive position), message_changes (read or wait for changes), wait_messages (watch selected chat_jids for upserts), list_chats, list_contacts, resolve_recipient (rank names, numbers, aliases, tags and groups), save_contact (account-wide), list_polls, poll_info (choices and partial observed votes), message_edits, lists and list_members (observed WhatsApp Lists), contact_labels (find local aliases and tags), set_alias/remove_alias/add_tag/remove_tag (local to this account), get_messages (chat history with filters), search_messages (find text across all stored chats on one device), message_context (surrounding messages), export_archive (all stored chats oldest first), export_messages (one chat oldest first), prune_groups and purge_local (local only, preview unless confirm=true), repair_history (find gaps or missing metadata and request targeted sync), history_plan (preview ready and blocked chats without requesting history), history_coverage (stored date range), history_gaps (find long pauses for review), list_calls, mute/unmute, archive/unarchive, delete (remove this account’s chat and local history), pin/unpin, read (mark the chat as read or unread, without read receipts), set_disappearing (disappearing-message timer), backfill_history (request older batches for multiple chats), or request_history (ask the phone to sync older messages of a chat)."),
		mcpg.WithTitleAnnotation("Chat Management"),
		mcpg.WithReadOnlyHintAnnotation(false),
		mcpg.WithDestructiveHintAnnotation(true),
		mcpg.WithIdempotentHintAnnotation(false),
		mcpg.WithRawInputSchema(json.RawMessage(chatSchema)),
	)
	mcpServer.AddTool(tool, h.handleChat)
}

func (h *ChatHandler) handleChat(ctx context.Context, request mcpg.CallToolRequest) (*mcpg.CallToolResult, error) {
	ctx, _, err := resolveDeviceContext(ctx, request, h.resolver)
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}

	action, err := request.RequireString("action")
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}
	// Same as whatsapp_message/whatsapp_group: a bare number gets @s.whatsapp.net, a bare ID over 15 digits gets @g.us.
	chatJID := request.GetString("chat_jid", "")
	utils.SanitizePhone(&chatJID)

	switch action {
	case "list_chats", "history_plan":
		req := domainChat.ListChatsRequest{
			Limit:    request.GetInt("limit", 0),
			Offset:   request.GetInt("offset", 0),
			Search:   request.GetString("search", ""),
			HasMedia: request.GetBool("has_media", false),
		}
		if archived, ok := request.GetArguments()["archived"].(bool); ok {
			req.Archived = &archived
		}
		if action == "history_plan" {
			plan, err := h.chatService.HistoryPlan(ctx, req)
			if err != nil {
				return mcpg.NewToolResultError(err.Error()), nil
			}
			return mcpg.NewToolResultStructuredOnly(plan), nil
		}
		resp, err := h.chatService.ListChats(ctx, req)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "list_polls", "poll_info", "message_edits", "lists", "list_members":
		q := domainChat.ArchiveQuery{ChatJID: chatJID, Limit: request.GetInt("limit", 25), Offset: request.GetInt("offset", 0)}
		var data any
		result := map[string]any{}
		switch action {
		case "poll_info", "list_polls":
			if action == "poll_info" {
				q.MessageID = request.GetString("message_id", "")
				q.Offset = 0
				q.Limit = 1
			}
			data, err = h.chatService.StoredPolls(ctx, q)
		case "message_edits":
			q.MessageID = request.GetString("message_id", "")
			data, err = h.chatService.StoredEdits(ctx, q)
		default:
			if action == "list_members" {
				q.LabelID = request.GetString("label_id", "")
			}
			result["coverage"] = "observed_partial"
			data, err = h.chatService.ObservedLists(ctx, q)
		}
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		result["data"] = data
		return mcpg.NewToolResultStructuredOnly(result), nil
	case "wait_messages":
		ids, err := request.RequireStringSlice("chat_jids")
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		page, err := h.chatService.WaitMessages(ctx, ids, request.GetString("since", ""), request.GetInt("wait_seconds", 10), request.GetBool("incoming_only", false))
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(page), nil
	case "message_checkpoint", "message_changes":
		since, wait := "", 0
		if action == "message_changes" {
			since = request.GetString("since", "")
			if since == "" {
				return mcpg.NewToolResultError("provide since=beginning or next_checkpoint"), nil
			}
			wait = request.GetInt("wait_seconds", 0)
		}
		page, err := h.chatService.MessageChanges(ctx, since, request.GetInt("limit", 25), wait)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(page), nil
	case "save_contact":
		jid, err := h.chatService.SaveContact(ctx, domainChat.SaveContactRequest{Phone: request.GetString("phone", ""), Name: request.GetString("name", ""), FirstName: request.GetString("first_name", ""), AccountWide: request.GetBool("account_wide", false), Phonebook: request.GetBool("phonebook", false)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"jid": jid, "status": "submitted"}), nil
	case "resolve_recipient":
		page, err := h.chatService.ResolveRecipient(ctx, request.GetString("search", ""), request.GetInt("limit", 25), request.GetInt("offset", 0))
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(page), nil
	case "repair_history":
		result, err := h.chatService.RepairHistory(ctx, domainChat.RepairRequest{JID: chatJID, Mode: request.GetString("mode", "gaps"), Seconds: request.GetInt("min_gap_seconds", 86400), Count: request.GetInt("count", 50), Limit: request.GetInt("limit", 5), Offset: request.GetInt("offset", 0), Wait: request.GetInt("wait_seconds", 5), Preview: request.GetBool("dry_run", false)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"windows": result}), nil
	case "purge_local":
		status, err := h.chatService.PurgeLocal(ctx, chatJID, request.GetString("message_id", ""), request.GetBool("confirm", false))
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"status": status}), nil
	case "prune_groups":
		entries, err := h.chatService.PruneGroups(ctx, domainChat.PruneRequest{IDs: request.GetStringSlice("chat_jids", nil), Days: request.GetInt("days", 90), Confirm: request.GetBool("confirm", false), IncludeActive: request.GetBool("include_active", false)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"groups": entries}), nil
	case "list_calls":
		if h.calls == nil {
			return mcpg.NewToolResultError("call history unavailable"), nil
		}
		resp, err := h.calls.ListCallLogs(ctx, domainCall.ListCallLogsRequest{ChatJID: chatJID, Limit: request.GetInt("limit", 0), Offset: request.GetInt("offset", 0)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "history_gaps":
		gaps, err := h.chatService.HistoryGaps(ctx, chatJID, request.GetInt("min_gap_seconds", 86400), request.GetInt("limit", 25), request.GetInt("offset", 0))
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(map[string]any{"chat_jid": chatJID, "gaps": gaps}, "Long pauses can reflect normal inactivity. Use request_history with before_message_id to request earlier messages."), nil
	case "history_coverage":
		resp, err := h.chatService.HistoryCoverage(ctx, chatJID)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "mute", "unmute":
		seconds := request.GetInt("mute_seconds", 0)
		if action == "mute" {
			if _, set := request.GetArguments()["mute_seconds"]; !set {
				return mcpg.NewToolResultError("specify mute_seconds (0 means forever)"), nil
			}
		}
		err := h.chatService.MuteChat(ctx, domainChat.MuteChatRequest{ChatJID: chatJID, Muted: action == "mute", Seconds: seconds})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"chat_jid": chatJID, "muted": action == "mute", "mute_seconds": seconds}), nil
	case "contact_labels":
		resp, err := h.chatService.ContactLabels(ctx, domainChat.LabelQuery{JID: chatJID, Search: request.GetString("search", ""), Limit: request.GetInt("limit", 25), Offset: request.GetInt("offset", 0)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "set_alias", "remove_alias", "add_tag", "remove_tag":
		kind := "alias"
		if strings.HasSuffix(action, "_tag") {
			kind = "tag"
		}
		req := domainChat.LabelRequest{ContactLabel: domainChat.ContactLabel{JID: chatJID, Kind: kind, Value: request.GetString("label", "")}, Remove: strings.HasPrefix(action, "remove_")}
		if err := h.chatService.ChangeContactLabel(ctx, req); err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultText("Local contact labels updated"), nil
	case "list_contacts":
		if query := strings.ToLower(strings.TrimSpace(request.GetString("search", ""))); query != "" {
			limit, offset := request.GetInt("limit", 25), request.GetInt("offset", 0)
			if limit < 0 || limit > 100 || offset < 0 {
				return mcpg.NewToolResultError("invalid pagination"), nil
			}
			contacts, err := h.userService.MyListContacts(ctx, pagination.Request{})
			if err != nil {
				return mcpg.NewToolResultError(err.Error()), nil
			}
			matches := make([]domainUser.MyListContactsResponseData, 0)
			for _, contact := range contacts.Data {
				if strings.Contains(strings.ToLower(contact.Name), query) || strings.Contains(strings.ToLower(contact.JID.String()), query) {
					matches = append(matches, contact)
				}
			}
			return mcpg.NewToolResultStructuredOnly(pagination.Slice(matches, limit, offset)), nil
		}
		resp, err := h.userService.MyListContacts(ctx, pagination.Request{
			Limit:  request.GetInt("limit", 0),
			Offset: request.GetInt("offset", 0),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "message_context":
		anchor := strings.TrimSpace(request.GetString("message_id", ""))
		if anchor == "" || chatJID == "" {
			return mcpg.NewToolResultError("chat_jid and message_id are required"), nil
		}
		resp, err := h.chatService.GetChatMessages(ctx, domainChat.GetChatMessagesRequest{ChatJID: chatJID, AnchorID: anchor, Before: request.GetInt("before", 5), After: request.GetInt("after", 5)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "get_messages", "search_messages", "export_messages", "export_archive":
		if action == "search_messages" {
			if _, set := request.GetArguments()["chat_jid"]; set {
				return mcpg.NewToolResultError("omit chat_jid for search_messages"), nil
			}
		}
		var startTimePtr, endTimePtr *string
		if v := strings.TrimSpace(request.GetString("start_time", "")); v != "" {
			startTimePtr = &v
		}
		if v := strings.TrimSpace(request.GetString("end_time", "")); v != "" {
			endTimePtr = &v
		}
		var isFromMePtr *bool
		if args := request.GetArguments(); args != nil {
			if _, ok := args["is_from_me"]; ok {
				v := request.GetBool("is_from_me", false)
				isFromMePtr = &v
			}
		}
		sender := strings.TrimSpace(request.GetString("sender_jid", ""))
		utils.SanitizePhone(&sender)
		req := domainChat.GetChatMessagesRequest{
			StarredOnly:   request.GetBool("starred_only", false),
			ForwardedOnly: request.GetBool("forwarded_only", false),
			SenderJID:     sender, MessageType: request.GetString("message_type", ""), OldestFirst: action == "export_messages" || action == "export_archive",
			AcrossChats: action == "search_messages" || action == "export_archive",
			ChatJID:     chatJID,
			Limit:       request.GetInt("limit", 0),
			Offset:      request.GetInt("offset", 0),
			StartTime:   startTimePtr,
			EndTime:     endTimePtr,
			MediaOnly:   request.GetBool("media_only", false),
			IsFromMe:    isFromMePtr,
			Search:      request.GetString("search", ""),
		}
		resp, err := h.chatService.GetChatMessages(ctx, req)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		if req.AcrossChats {
			return mcpg.NewToolResultStructuredOnly(map[string]any{"data": resp.Data, "pagination": resp.Pagination}), nil
		}
		return mcpg.NewToolResultStructuredOnly(resp), nil
	case "delete":
		if err := h.chatService.DeleteChat(ctx, domainChat.DeleteChatRequest{ChatJID: chatJID}); err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultText("Chat deleted"), nil
	case "archive":
		req := domainChat.ArchiveChatRequest{
			ChatJID:  chatJID,
			Archived: request.GetBool("archived", false),
		}
		resp, err := h.chatService.ArchiveChat(ctx, req)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Message), nil
	case "pin":
		resp, err := h.chatService.PinChat(ctx, domainChat.PinChatRequest{
			ChatJID: chatJID,
			Pinned:  request.GetBool("pinned", false),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Message), nil
	case "read":
		var read *bool
		if args := request.GetArguments(); args != nil {
			if _, ok := args["read"]; ok {
				v := request.GetBool("read", false)
				read = &v
			}
		}
		resp, err := h.chatService.MarkChatAsRead(ctx, domainChat.MarkChatAsReadRequest{
			ChatJID: chatJID,
			Read:    read,
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Message), nil
	case "set_disappearing":
		// Check the range before converting: 4294967296 would wrap to 0 and silently disable the timer.
		timer := request.GetInt("timer_seconds", 0)
		if timer < 0 || int64(timer) > math.MaxUint32 {
			return mcpg.NewToolResultError("timer_seconds must be one of: 0 (off), 86400 (24h), 604800 (7d), 7776000 (90d)"), nil
		}
		resp, err := h.chatService.SetDisappearingTimer(ctx, domainChat.SetDisappearingTimerRequest{
			ChatJID:      chatJID,
			TimerSeconds: uint32(timer),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Message), nil
	case "backfill_history":
		jids, err := request.RequireStringSlice("chat_jids")
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		results, err := h.chatService.BackfillHistory(ctx, domainChat.BackfillRequest{ChatJIDs: jids, Count: request.GetInt("count", 50), MaxBatches: request.GetInt("max_batches", 1), WaitSeconds: request.GetInt("wait_seconds", 10)})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(map[string]any{"chats": results}), nil
	case "request_history":
		resp, err := h.chatService.RequestChatHistory(ctx, domainChat.RequestChatHistoryRequest{
			BeforeID: request.GetString("before_message_id", ""),
			ChatJID:  chatJID,
			Count:    request.GetInt("count", 0),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, "History sync requested successfully"), nil
	default:
		return mcpg.NewToolResultError(fmt.Sprintf("unknown chat action: %s", action)), nil
	}
}
