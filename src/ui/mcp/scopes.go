package mcp

import (
	"context"
	"fmt"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	mcpg "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// toolScopes maps every tool action to the OAuth scope it needs. A tool with
// a "" key needs that scope for every call. TestEveryToolActionHasAScope keeps
// this table complete when actions are added.
var toolScopes = map[string]map[string]string{
	"whatsapp_send": {"": oauth.ScopeSend},
	"whatsapp_schedule": {
		"list": oauth.ScopeRead, "get": oauth.ScopeRead,
		"pause": oauth.ScopeManage, "resume": oauth.ScopeManage, "cancel": oauth.ScopeManage,
	},
	"whatsapp_message": {
		"backfill_media": oauth.ScopeRead, "download_media_batch": oauth.ScopeRead, "download_media": oauth.ScopeRead,
		"react": oauth.ScopeSend, "edit": oauth.ScopeSend, "select_reply": oauth.ScopeSend, "poll_vote": oauth.ScopeSend,
		"mark_read": oauth.ScopeManage, "mark_played": oauth.ScopeManage,
		"star": oauth.ScopeManage, "unstar": oauth.ScopeManage, "pin": oauth.ScopeManage, "unpin": oauth.ScopeManage,
		"revoke": oauth.ScopeDelete, "delete": oauth.ScopeDelete,
	},
	"whatsapp_chat": {
		"wait_messages": oauth.ScopeRead, "message_checkpoint": oauth.ScopeRead, "message_changes": oauth.ScopeRead, "lists": oauth.ScopeRead, "list_members": oauth.ScopeRead, "message_edits": oauth.ScopeRead, "list_polls": oauth.ScopeRead, "poll_info": oauth.ScopeRead,
		"repair_history": oauth.ScopeManage, "purge_local": oauth.ScopeDelete, "prune_groups": oauth.ScopeDeleteChat, "save_contact": oauth.ScopeManage, "resolve_recipient": oauth.ScopeRead, "list_chats": oauth.ScopeRead, "list_contacts": oauth.ScopeRead, "contact_labels": oauth.ScopeRead,
		"set_alias": oauth.ScopeManage, "remove_alias": oauth.ScopeManage, "add_tag": oauth.ScopeManage, "remove_tag": oauth.ScopeManage, "get_messages": oauth.ScopeRead, "search_messages": oauth.ScopeRead,
		"message_context": oauth.ScopeRead, "export_archive": oauth.ScopeRead, "export_messages": oauth.ScopeRead, "history_plan": oauth.ScopeRead, "history_gaps": oauth.ScopeRead, "history_coverage": oauth.ScopeRead, "list_calls": oauth.ScopeRead,
		"mute": oauth.ScopeManage, "unmute": oauth.ScopeManage,
		"archive": oauth.ScopeManage, "pin": oauth.ScopeManage, "read": oauth.ScopeManage,
		"set_disappearing": oauth.ScopeManage, "request_history": oauth.ScopeManage, "backfill_history": oauth.ScopeManage,
		"delete": oauth.ScopeDeleteChat,
	},
	"whatsapp_group": {
		"community_groups": oauth.ScopeRead, "community_link": oauth.ScopeManage, "community_unlink": oauth.ScopeDelete,
		"info_from_link": oauth.ScopeRead, "info": oauth.ScopeRead, "participants": oauth.ScopeRead, "join_requests": oauth.ScopeRead,
		"create": oauth.ScopeManage, "join_with_link": oauth.ScopeManage, "add_participants": oauth.ScopeManage,
		"promote": oauth.ScopeManage, "demote": oauth.ScopeManage, "invite_link": oauth.ScopeManage,
		"set_name": oauth.ScopeManage, "set_topic": oauth.ScopeManage, "set_settings": oauth.ScopeManage,
		"set_photo": oauth.ScopeManage, "remove_photo": oauth.ScopeManage, "manage_join_requests": oauth.ScopeManage,
		"leave": oauth.ScopeDelete, "remove_participants": oauth.ScopeDelete,
	},
	"whatsapp_app": {
		"status":   oauth.ScopeRead,
		"login_qr": oauth.ScopeSession, "login_code": oauth.ScopeSession, "logout": oauth.ScopeSession, "reconnect": oauth.ScopeSession,
	},
	"whatsapp_newsletter": {
		"info": oauth.ScopeRead, "directory": oauth.ScopeRead, "messages": oauth.ScopeRead,
		"message_updates": oauth.ScopeRead, "live_updates_list": oauth.ScopeRead,
		"follow": oauth.ScopeManage, "unfollow": oauth.ScopeManage, "create": oauth.ScopeManage,
		"mute": oauth.ScopeManage, "unmute": oauth.ScopeManage,
		"live_updates_subscribe": oauth.ScopeManage, "live_updates_unsubscribe": oauth.ScopeManage,
	},
	"whatsapp_user": {
		"info": oauth.ScopeRead, "check": oauth.ScopeRead, "business_profile": oauth.ScopeRead, "avatar": oauth.ScopeRead,
		"my_privacy": oauth.ScopeRead, "my_groups": oauth.ScopeRead, "my_newsletters": oauth.ScopeRead, "my_contacts_detailed": oauth.ScopeRead,
		"subscribe_presence": oauth.ScopeManage, "set_push_name": oauth.ScopeManage, "set_about": oauth.ScopeManage,
		"set_avatar": oauth.ScopeManage, "remove_avatar": oauth.ScopeManage,
	},
}

// requiredScope fails closed: an unmapped tool or action needs a scope no grant has.
func requiredScope(tool, action string) string {
	actions := toolScopes[tool]
	if scope, ok := actions[""]; ok {
		return scope
	}
	if scope, ok := actions[action]; ok {
		return scope
	}
	return "unmapped:" + tool + "/" + action
}

// scopeToolFilter hides tools the token cannot use for any action.
// shortcut: a visible tool still lists every action in its schema; the
// middleware rejects the ungranted ones. Narrow the enum if clients need it.
func scopeToolFilter(ctx context.Context, tools []mcpg.Tool) []mcpg.Tool {
	grant, ok := oauth.MCPGrant(ctx)
	if !ok {
		return tools
	}
	visible := tools[:0:0]
	for _, tool := range tools {
		for _, scope := range toolScopes[tool.Name] {
			if grant.Allows(scope) {
				visible = append(visible, tool)
				break
			}
		}
	}
	return visible
}

// scopeMiddleware rejects a call whose action needs a scope the token lacks.
func scopeMiddleware(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, request mcpg.CallToolRequest) (*mcpg.CallToolResult, error) {
		if grant, ok := oauth.MCPGrant(ctx); ok {
			action := request.GetString("action", "")
			if scope := requiredScope(request.Params.Name, action); !grant.Allows(scope) {
				return mcpg.NewToolResultError(fmt.Sprintf(
					"insufficient scope: %s %s requires %s; re-authorize this client with that permission",
					request.Params.Name, action, scope)), nil
			}
		}
		return next(ctx, request)
	}
}
