package whatsapp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/call"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// The wire reason is an arbitrary string. Never log or persist unknown values.
func safeCallReason(raw string) string {
	switch value := strings.ToLower(strings.TrimSpace(raw)); value {
	case "", "missed", "unanswered", "no_answer", "no-answer", "timeout", "busy",
		"reject", "rejected", "declined", "accepted", "accepted_elsewhere",
		"hangup", "cancel", "cancelled", "normal", "failed", "ended":
		return value
	default:
		return "other"
	}
}

func transitionCall(info *call.CallMetadata, event, reason string, elapsed time.Duration) string {
	// An offer, transient timeout or normal termination is not proof of a miss.
	if info.AutoRejected || (info.Source != "" && info.Source != "lifecycle") ||
		(info.Outcome != "" && info.Outcome != "missed" && info.Outcome != "likely_missed") {
		return ""
	}
	switch event {
	case EventTypeCallAccept:
		info.Outcome = "accepted"
	case EventTypeCallReject:
		info.Outcome = "rejected"
	case EventTypeCallTerminate:
		switch reason {
		case "missed", "unanswered", "no_answer", "no-answer":
			info.Outcome = "missed"
		case "reject", "rejected", "declined":
			info.Outcome = "rejected"
		case "accepted", "accepted_elsewhere":
			info.Outcome = reason
		default:
			if info.Source == "lifecycle" {
				return ""
			}
			// Local heuristic, not a protocol guarantee. Only infer on the first
			// reasonless termination in the observed unanswered ringing window.
			// Exclude short hangups, stale events and longer possible conversations.
			if reason == "" && elapsed >= 30*time.Second && elapsed <= time.Minute {
				info.Outcome = "likely_missed"
			}
		}
		info.TerminationReason = reason
	default:
		return ""
	}
	info.Source = "lifecycle"
	if info.Outcome == "" {
		return "Incoming call (ended)"
	}
	return "Incoming call (" + info.Outcome + ")"
}

func recordCallState(ctx context.Context, repo storage.IChatStorageRepository, client *whatsmeow.Client, meta types.BasicCallMeta, event, reason string) string {
	if repo == nil || client == nil || client.Store == nil || client.Store.ID == nil || meta.CallID == "" ||
		!meta.GroupJID.IsEmpty() || meta.CallCreator.IsEmpty() {
		return "unmatched"
	}
	ctx = effectiveStorageContext(ctx, repo)
	device := StorageDeviceID(ctx, client)
	peer := NormalizeJIDFromLID(ctx, meta.CallCreator, client).ToNonAD()
	if device == "" || peer.String() == device || (peer.Server != types.DefaultUserServer && peer.Server != types.HiddenUserServer) {
		return "unmatched"
	}
	// For accept/reject From may refer to a companion. Only the original
	// incoming creator and exact call key can select an existing offer.
	for attempt := 0; attempt < 2; attempt++ {
		row, err := repo.GetMessageByIDChatAndDevice(device, peer.String(), "call:"+meta.CallID)
		if err != nil {
			return "read_error"
		}
		if row == nil || row.IsFromMe || row.MediaType != "call" || row.Sender != peer.String() {
			return "unmatched"
		}
		var info call.CallMetadata
		if json.Unmarshal([]byte(row.CallMetadata), &info) != nil || info.CallID != meta.CallID || info.GroupJID != "" {
			return "unmatched"
		}
		var elapsed time.Duration
		if !meta.Timestamp.IsZero() && !row.Timestamp.IsZero() {
			elapsed = meta.Timestamp.Sub(row.Timestamp)
		}
		content := transitionCall(&info, event, reason, elapsed)
		if content == "" {
			return "preserved"
		}
		data, err := json.Marshal(info)
		if err != nil {
			return "encode_error"
		}
		updated, err := repo.UpdateCallState(ctx, row, content, string(data))
		if err != nil {
			return "write_error"
		}
		if updated {
			if info.Outcome == "" {
				return "unknown"
			}
			return info.Outcome
		}
	}
	return "concurrent_update"
}
