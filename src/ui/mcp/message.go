package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	domainChat "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	domainMessage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/mediastore"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	mcpg "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type MessageHandler struct {
	chats          domainChat.IChatUsecase
	messageService domainMessage.IMessageUsecase
	resolver       deviceResolver
}

func InitMcpMessage(messageService domainMessage.IMessageUsecase, resolver deviceResolver) *MessageHandler {
	return &MessageHandler{messageService: messageService, resolver: resolver}
}

func (h *MessageHandler) AddMessageTools(mcpServer *server.MCPServer) {
	tool := mcpg.NewTool("whatsapp_message",
		mcpg.WithDescription("Operate on an existing WhatsApp message: react, select_reply (reply to an incoming list or button using a stored choice_id), poll_vote, edit, revoke (delete for everyone), delete (for me), mark_read, mark_played, star, unstar, pin, unpin, download_media, backfill_media (scan a page and recover missing files), or download_media_batch (save selected attachments in one chat, with phone recovery for expired files)."),
		mcpg.WithTitleAnnotation("Message Operations"),
		mcpg.WithReadOnlyHintAnnotation(false),
		mcpg.WithDestructiveHintAnnotation(true),
		mcpg.WithIdempotentHintAnnotation(false),
		mcpg.WithRawInputSchema(json.RawMessage(messageSchema)),
	)
	mcpServer.AddTool(tool, h.handleMessage)
}

// handleMessage runs a whatsapp_message action on an existing message.
func (h *MessageHandler) handleMessage(ctx context.Context, request mcpg.CallToolRequest) (*mcpg.CallToolResult, error) {
	ctx, device, err := resolveDeviceContext(ctx, request, h.resolver)
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}

	action, err := request.RequireString("action")
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}
	phone, err := request.RequireString("phone")
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}
	utils.SanitizePhone(&phone)
	if action == "download_media_batch" || action == "backfill_media" {
		paired := device.PairedSender()
		if paired == nil || ctx.Value(inlineMediaAuthKey{}) != true {
			return mcpg.NewToolResultError("authenticated paired device required"), nil
		}
		if action == "backfill_media" {
			if h.chats == nil || phone == "" {
				return mcpg.NewToolResultError("chat store and phone required"), nil
			}
			ctx = whatsapp.ContextWithDevice(ctx, paired)
			page, err := h.chats.GetChatMessages(ctx, domainChat.GetChatMessagesRequest{ChatJID: phone, MediaOnly: true, MessageType: request.GetString("message_type", ""), Limit: request.GetInt("limit", 25), Offset: request.GetInt("offset", 0)})
			if err != nil {
				return mcpg.NewToolResultError(err.Error()), nil
			}
			ids := make([]string, 0, len(page.Data))
			for _, m := range page.Data {
				ids = append(ids, m.ID)
			}
			return h.downloadBatch(ctx, phone, ids), nil
		}
		ids, err := request.RequireStringSlice("message_ids")
		if err != nil || len(ids) == 0 || len(ids) > 25 || phone == "" {
			return mcpg.NewToolResultError("expected phone and 1-25 message IDs"), nil
		}
		return h.downloadBatch(whatsapp.ContextWithDevice(ctx, paired), phone, ids), nil
	}
	messageID, err := request.RequireString("message_id")
	if err != nil {
		return mcpg.NewToolResultError(err.Error()), nil
	}

	switch action {
	case "select_reply":
		res, err := h.messageService.SelectReply(ctx, phone, messageID, request.GetString("choice_id", ""))
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructuredOnly(res), nil
	case "poll_vote":
		options, err := request.RequireStringSlice("options")
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		resp, err := h.messageService.PollVote(ctx, domainMessage.PollVoteRequest{MessageID: messageID, Phone: phone, Options: options})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Status), nil
	case "react":
		resp, err := h.messageService.ReactMessage(ctx, domainMessage.ReactionRequest{
			MessageID: messageID, Phone: phone, Emoji: request.GetString("emoji", ""),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Reaction sent (message ID: %s)", resp.MessageID)), nil
	case "edit":
		resp, err := h.messageService.UpdateMessage(ctx, domainMessage.UpdateMessageRequest{
			MessageID: messageID, Phone: phone, Message: request.GetString("message", ""),
			Link:      request.GetString("link", ""),
			MediaType: request.GetString("media_type", ""),
		})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Message edited (ID: %s)", resp.MessageID)), nil
	case "revoke":
		resp, err := h.messageService.RevokeMessage(ctx, domainMessage.RevokeRequest{MessageID: messageID, Phone: phone})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Message revoked (ID: %s)", resp.MessageID)), nil
	case "delete":
		if err := h.messageService.DeleteMessage(ctx, domainMessage.DeleteRequest{MessageID: messageID, Phone: phone}); err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultText(fmt.Sprintf("Message %s deleted", messageID)), nil
	case "mark_read":
		resp, err := h.messageService.MarkAsRead(ctx, domainMessage.MarkAsReadRequest{MessageID: messageID, Phone: phone})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Message marked as read (ID: %s)", resp.MessageID)), nil
	case "mark_played":
		resp, err := h.messageService.MarkAsPlayed(ctx, domainMessage.MarkAsPlayedRequest{MessageID: messageID, Phone: phone})
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Message marked as played (ID: %s)", resp.MessageID)), nil
	case "star", "unstar":
		isStarred := action == "star"
		if err := h.messageService.StarMessage(ctx, domainMessage.StarRequest{
			MessageID: messageID, Phone: phone, IsStarred: isStarred,
		}); err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultText(fmt.Sprintf("Message %s star=%t", messageID, isStarred)), nil
	case "pin", "unpin":
		pin := domainMessage.PinRequest{MessageID: messageID, Phone: phone, IsPinned: action == "pin"}
		if _, ok := request.GetArguments()["duration"]; ok {
			seconds := request.GetFloat("duration", -1)
			duration := uint32(seconds)
			if float64(duration) != seconds {
				return mcpg.NewToolResultError("duration must be an unsigned integer"), nil
			}
			pin.Duration = &duration
		}
		resp, err := h.messageService.PinMessage(ctx, pin)
		if err != nil {
			return mcpg.NewToolResultError(err.Error()), nil
		}
		return mcpg.NewToolResultStructured(resp, resp.Status), nil
	case "download_media":
		mode := request.GetString("return", "path")
		if mode != "path" && mode != "content" && mode != "chunk" && mode != "transfer" {
			return mcpg.NewToolResultError("return must be path, content, transfer or chunk"), nil
		}
		if mode != "path" && ctx.Value(inlineMediaAuthKey{}) != true {
			return mcpg.NewToolResultError("Inline media requires MCP authentication. Configure APP_BASIC_AUTH."), nil
		}
		if mode == "transfer" {
			r, _ := ctx.Value(transferContextKey{}).(*Transfers)
			if r == nil {
				return mcpg.NewToolResultError("direct transfers unavailable"), nil
			}
			media, err := h.messageService.DownloadMedia(ctx, domainMessage.DownloadMediaRequest{MessageID: messageID, Phone: phone, Chunked: true})
			if err != nil {
				return mcpg.NewToolResultError(utils.MediaErrorForLog(err).Error()), nil
			}
			file, err := mediastore.OpenMedia(ctx, media.FilePath)
			if err != nil {
				return mcpg.NewToolResultError("cannot open downloaded media"), nil
			}
			defer file.Close()
			return r.issue(&transfer{path: media.FilePath, filename: media.Filename, size: file.Size, modified: file.ModTime.UnixNano()}), nil
		}
		if mode == "chunk" {
			return h.mediaChunk(ctx, device, phone, messageID, request.GetString("cursor", "")), nil
		}
		resp, err := h.messageService.DownloadMedia(ctx, domainMessage.DownloadMediaRequest{MessageID: messageID, Phone: phone, Inline: mode == "content"})
		if err != nil {
			return mcpg.NewToolResultError(utils.MediaErrorForLog(err).Error()), nil
		}
		if mode == "content" {
			return inlineMediaResult(ctx, resp), nil
		}
		return mcpg.NewToolResultStructured(resp, fmt.Sprintf("Media saved to %s (%s)", resp.FilePath, resp.MediaType)), nil
	default:
		return mcpg.NewToolResultError(fmt.Sprintf("unknown message action: %s", action)), nil
	}
}

func inlineMediaResult(ctx context.Context, media domainMessage.DownloadMediaResponse) *mcpg.CallToolResult {
	const limit = utils.InlineMediaMaxBytes
	file, err := mediastore.OpenMedia(ctx, media.FilePath)
	if err != nil {
		return mcpg.NewToolResultError(fmt.Sprintf("Cannot open downloaded media: %v", utils.MediaErrorForLog(err)))
	}
	defer file.Close()
	if file.Size > limit {
		return mcpg.NewToolResultError(utils.InlineMediaSizeError(media.MediaType, uint64(file.Size), false).Error())
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return mcpg.NewToolResultError(fmt.Sprintf("Cannot read downloaded media: %v", utils.MediaErrorForLog(err)))
	}
	if len(data) > limit {
		return mcpg.NewToolResultError(utils.InlineMediaSizeError(media.MediaType, uint64(len(data)), true).Error())
	}
	media.FileSize = int64(len(data))
	media.FilePath = ""
	media.Status = "Media downloaded successfully"
	mimeType := media.MIMEType
	if mimeType == "" || mimeType == "application/octet-stream" || media.MediaType == "image" {
		// Stored images may be labelled JPEG even when their bytes are PNG.
		mimeType = http.DetectContentType(data)
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	result := mcpg.NewToolResultStructured(media, fmt.Sprintf("%s (%s, %d bytes)", media.Filename, mimeType, len(data)))
	var block mcpg.Content
	switch {
	case media.MediaType == "image" && strings.HasPrefix(mimeType, "image/"):
		block = mcpg.NewImageContent(encoded, mimeType)
	case (media.MediaType == "audio" || media.MediaType == "ptt") && strings.HasPrefix(mimeType, "audio/"):
		block = mcpg.NewAudioContent(encoded, mimeType)
	default:
		block = mcpg.NewEmbeddedResource(mcpg.BlobResourceContents{
			URI: "gowa-media:/" + url.PathEscape(media.Filename), MIMEType: mimeType, Blob: encoded,
		})
	}
	result.Content = append(result.Content, block)
	return result
}

// Keep one active download per batch and reuse the single-message recovery path.
// Never return raw transport errors, which may contain private media URLs.
func (h *MessageHandler) downloadBatch(ctx context.Context, phone string, ids []string) *mcpg.CallToolResult {
	seen := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || seen[id] {
			return mcpg.NewToolResultError("message IDs must be nonempty and unique")
		}
		seen[id] = true
	}
	results := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		item := map[string]any{"message_id": id, "status": "failed"}
		res, err := h.messageService.DownloadMedia(ctx, domainMessage.DownloadMediaRequest{Phone: phone, MessageID: id, Chunked: true})
		if err == nil {
			item["status"] = "saved"
			if res.Cached {
				item["status"] = "cached"
			}
			item["filename"] = res.Filename
			item["file_path"] = res.FilePath
			item["file_size"] = res.FileSize
		}
		results = append(results, item)
	}
	return mcpg.NewToolResultStructuredOnly(map[string]any{"data": results, "cancelled": ctx.Err() != nil})
}
