package validations

import (
	"context"
	"regexp"
	"strings"

	domainChat "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	pkgError "github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/error"
	validation "github.com/go-ozzo/ozzo-validation/v4"
)

func ValidateListChats(ctx context.Context, request *domainChat.ListChatsRequest) error {
	err := validation.ValidateStructWithContext(ctx, request,
		listLimit(&request.Limit),
		validation.Field(&request.Offset, validation.Min(0)),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

func ValidateGetChatMessages(ctx context.Context, request *domainChat.GetChatMessagesRequest) error {
	if request.AnchorID != "" && (request.AcrossChats || request.Before < 0 || request.Before > 100 || request.After < 0 || request.After > 100 || request.Offset != 0 || request.Search != "" || request.IsFromMe != nil || request.MediaOnly || request.MessageType != "" || request.SenderJID != "" || request.StartTime != nil || request.EndTime != nil) {
		return pkgError.ValidationError("context needs a single chat, an anchor and 0-100 rows on each side without filters")
	}
	if request.AcrossChats {
		request.Search = strings.TrimSpace(request.Search)
	}
	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.MessageType, validation.In("text", "image", "audio", "ptt", "video", "document", "sticker", "call")),
		validation.Field(&request.ChatJID, validation.When(request.AcrossChats, validation.Empty).Else(validation.Required)),
		validation.Field(&request.Search, validation.When(request.AcrossChats && !request.OldestFirst && !request.StarredOnly && !request.ForwardedOnly, validation.Required), validation.When(request.AcrossChats, validation.Length(0, 512))),
		listLimit(&request.Limit),
		validation.Field(&request.Offset, validation.Min(0)),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

func ValidatePinChat(ctx context.Context, request *domainChat.PinChatRequest) error {
	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.ChatJID, validation.Required),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

// ValidTimerValues contains WhatsApp's allowed disappearing message durations in seconds
var ValidTimerValues = []uint32{
	0,       // Disabled
	86400,   // 24 hours
	604800,  // 7 days
	7776000, // 90 days
}

func ValidateSetDisappearingTimer(ctx context.Context, request *domainChat.SetDisappearingTimerRequest) error {
	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.ChatJID, validation.Required),
		validation.Field(&request.TimerSeconds, validation.By(validateTimerValue)),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

func validateTimerValue(value any) error {
	timer, ok := value.(uint32)
	if !ok {
		return pkgError.ValidationError("timer_seconds must be a valid number")
	}
	for _, valid := range ValidTimerValues {
		if timer == valid {
			return nil
		}
	}
	return pkgError.ValidationError("timer_seconds must be one of: 0 (off), 86400 (24h), 604800 (7d), 7776000 (90d)")
}

func ValidateMarkChatAsRead(ctx context.Context, request *domainChat.MarkChatAsReadRequest) error {
	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.ChatJID, validation.Required),
		validation.Field(&request.Read, validation.NotNil),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

// MaxRequestChatHistoryCount caps how many older messages can be requested
// from the phone in a single on-demand history sync request.
const MaxRequestChatHistoryCount = 500

func ValidateRequestChatHistory(ctx context.Context, request *domainChat.RequestChatHistoryRequest) error {
	// Set default count if not provided
	if request.Count == 0 {
		request.Count = 50
	}

	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.ChatJID, validation.Required),
		validation.Field(&request.Count, validation.Min(1), validation.Max(MaxRequestChatHistoryCount)),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

func ValidateArchiveChat(ctx context.Context, request *domainChat.ArchiveChatRequest) error {
	err := validation.ValidateStructWithContext(ctx, request,
		validation.Field(&request.ChatJID, validation.Required),
	)

	if err != nil {
		return pkgError.ValidationError(err.Error())
	}

	return nil
}

var deletableChat = regexp.MustCompile(`^([1-9][0-9]{0,14}@s\.whatsapp\.net|[0-9]+@lid|[0-9]+(-[0-9]+)?@g\.us)$`)

func ValidateDeleteChat(ctx context.Context, request domainChat.DeleteChatRequest) error {
	if err := validation.ValidateStructWithContext(ctx, &request,
		validation.Field(&request.ChatJID, validation.Required, validation.Match(deletableChat)),
	); err != nil {
		return pkgError.ValidationError(err.Error())
	}
	return nil
}

func ValidateMuteChat(request domainChat.MuteChatRequest) error {
	if strings.TrimSpace(request.ChatJID) == "" || request.Seconds < 0 || int64(request.Seconds) > 9223372036 || (!request.Muted && request.Seconds != 0) {
		return pkgError.ValidationError("invalid chat or mute duration")
	}
	return nil
}
