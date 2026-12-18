package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	chat "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
	"go.mau.fi/whatsmeow/types"
)

var historyJID = regexp.MustCompile(`^([0-9]+@(s\.whatsapp\.net|lid)|[0-9]+(-[0-9]+)?@g\.us)$`)

type historySource interface {
	HistoryCoverage(context.Context, string) (chat.HistoryCoverageResponse, error)
	RequestChatHistory(context.Context, chat.RequestChatHistoryRequest) (chat.RequestChatHistoryResponse, error)
}

func (s serviceChat) BackfillHistory(ctx context.Context, req chat.BackfillRequest) ([]chat.BackfillResult, error) {
	slot, _ := whatsapp.DeviceFromContext(ctx)
	paired := slot.PairedSender()
	if paired == nil {
		return nil, fmt.Errorf("backfill requires a paired device")
	}
	// Keep a later pairing of the same slot out of this multi-request operation.
	return backfill(whatsapp.ContextWithDevice(ctx, paired), s, req, 500*time.Millisecond)
}

func backfill(ctx context.Context, src historySource, req chat.BackfillRequest, poll time.Duration) ([]chat.BackfillResult, error) {
	if len(req.ChatJIDs) == 0 || len(req.ChatJIDs) > 25 || req.MaxBatches < 1 || req.MaxBatches > 100 || req.WaitSeconds < 1 || req.WaitSeconds > 60 || req.Count < 1 || req.Count > validations.MaxRequestChatHistoryCount {
		return nil, fmt.Errorf("invalid backfill bounds")
	}
	// Validate the entire plan before asking the phone for anything.
	seen := make(map[string]bool)
	var chats []string
	for _, raw := range req.ChatJIDs {
		name := strings.TrimPrefix(strings.TrimSpace(raw), "+")
		utils.SanitizePhone(&name)
		jid, err := types.ParseJID(name)
		if err != nil || !historyJID.MatchString(name) {
			return nil, fmt.Errorf("expected person or group JID")
		}
		key := jid.ToNonAD().String()
		if !seen[key] {
			seen[key] = true
			chats = append(chats, key)
		}
	}
	results := make([]chat.BackfillResult, 0, len(chats))
	for _, jid := range chats {
		if ctx.Err() != nil {
			break
		}
		results = append(results, backfillChat(ctx, src, req, jid, poll))
	}
	if len(results) == 0 && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return results, nil
}

func backfillChat(ctx context.Context, src historySource, req chat.BackfillRequest, jid string, poll time.Duration) chat.BackfillResult {
	result := chat.BackfillResult{ChatJID: jid}
	stop := func(reason string) chat.BackfillResult { result.Status = reason; return result }
	first, err := src.HistoryCoverage(ctx, jid)
	if err != nil {
		return stop("coverage_failed")
	}
	if !first.HasAnchor {
		return stop("no_anchor")
	}
	result.InitialOldestID = first.OldestID
	result.OldestID, result.OldestTime = first.OldestID, first.OldestTime
	for batch := 0; batch < req.MaxBatches; batch++ {
		if ctx.Err() != nil {
			return stop("cancelled")
		}
		sent, err := src.RequestChatHistory(ctx, chat.RequestChatHistoryRequest{ChatJID: jid, Count: req.Count})
		if err != nil {
			return stop("request_failed")
		}
		result.Requests++
		// Only advance on an older stored row. A timeout is not proof of a complete archive.
		wait, cancel := context.WithTimeout(ctx, time.Duration(req.WaitSeconds)*time.Second)
		next, reason := waitForOlder(wait, src, jid, sent, poll)
		cancel()
		if reason == "no_progress" {
			if service, ok := src.(serviceChat); ok {
				next, reason = service.retryAnchors(ctx, jid, sent, req, &result, poll)
			}
		}
		if reason != "" {
			return stop(reason)
		}
		result.OldestID, result.OldestTime = next.OldestID, next.OldestTime
	}
	return stop("batch_limit")
}

func waitForOlder(ctx context.Context, src historySource, jid string, sent chat.RequestChatHistoryResponse, poll time.Duration) (chat.HistoryCoverageResponse, string) {
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	anchor, err := time.Parse(time.RFC3339, sent.AnchorTimestamp)
	if err != nil {
		return chat.HistoryCoverageResponse{}, "invalid_anchor"
	}
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				return chat.HistoryCoverageResponse{}, "cancelled"
			}
			return chat.HistoryCoverageResponse{}, "no_progress"
		case <-ticker.C:
			next, err := src.HistoryCoverage(ctx, jid)
			if err != nil {
				// The final tick can overlap cancellation of the database query.
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == context.DeadlineExceeded {
					return next, "no_progress"
				}
				if ctx.Err() == context.Canceled {
					return next, "cancelled"
				}
				return next, "coverage_failed"
			}
			if !next.HasAnchor {
				return next, "no_anchor"
			}
			ts, err := time.Parse(time.RFC3339, next.OldestTime)
			if err != nil {
				return next, "invalid_anchor"
			}
			if ts.Before(anchor) || (ts.Equal(anchor) && next.OldestID < sent.AnchorMessageID) {
				return next, ""
			}
		}
	}
}

func (s serviceChat) HistoryGaps(ctx context.Context, jid string, seconds, limit, offset int) ([]chat.HistoryGap, error) {
	device := storageDeviceID(ctx)
	if device == "" || !historyJID.MatchString(jid) || seconds < 1 || limit < 1 || limit > 100 || offset < 0 {
		return nil, fmt.Errorf("expected a person or group chat, positive gap, limit 1-100 and nonnegative offset")
	}
	return s.chatStorageRepo.HistoryGaps(ctx, device, jid, seconds, limit, offset)
}

// HistoryPlan previews a page without sending any history requests. Pin a
// single account for every lookup even if the device slot is paired again.
func (s serviceChat) HistoryPlan(ctx context.Context, req chat.ListChatsRequest) (chat.HistoryPlanResponse, error) {
	var out chat.HistoryPlanResponse
	slot, _ := whatsapp.DeviceFromContext(ctx)
	paired := slot.PairedSender()
	if paired == nil {
		return out, fmt.Errorf("history plan requires a paired device")
	}
	ctx = whatsapp.ContextWithDevice(ctx, paired)
	page, err := s.ListChats(ctx, req)
	if err != nil {
		return out, err
	}
	out.Pagination = page.Pagination
	out.Data = make([]chat.HistoryPlanEntry, 0, len(page.Data))
	out.Ready = []string{}
	for _, item := range page.Data {
		if err := ctx.Err(); err != nil {
			return chat.HistoryPlanResponse{}, err
		}
		entry := chat.HistoryPlanEntry{Name: item.Name, Status: "unsupported_chat"}
		entry.ChatJID = item.JID
		if historyJID.MatchString(item.JID) {
			entry.HistoryCoverageResponse, err = s.HistoryCoverage(ctx, item.JID)
			if err != nil {
				return chat.HistoryPlanResponse{}, err
			}
			entry.Status = "no_local_anchor"
			if entry.HasAnchor {
				entry.Status = "ready"
				out.Ready = append(out.Ready, item.JID)
			}
		}
		out.Data = append(out.Data, entry)
	}
	return out, nil
}

// The primary device can recognize only one of a contact's two identities.
// Retry silence only, comparing every attempt with the original oldest row.
func (s serviceChat) retryAnchors(ctx context.Context, jid string, original chat.RequestChatHistoryResponse, req chat.BackfillRequest, result *chat.BackfillResult, poll time.Duration) (chat.HistoryCoverageResponse, string) {
	var empty chat.HistoryCoverageResponse
	client := whatsapp.ClientFromContext(ctx)
	parsed, err := types.ParseJID(jid)
	if err != nil || client == nil || client.Store == nil {
		return empty, "no_progress"
	}
	alt, err := counterpartJID(ctx, client.Store.LIDs, parsed)
	if err != nil {
		return empty, "lookup_failed"
	}
	later, err := s.chatStorageRepo.NextHistoryAnchor(ctx, storageDeviceID(ctx), jid, original.AnchorMessageID)
	if err != nil {
		return empty, "lookup_failed"
	}
	for _, id := range []string{original.AnchorMessageID, later} {
		if id == "" {
			continue
		}
		for _, alternate := range []bool{false, true} {
			if alternate && alt.IsEmpty() || !alternate && id == original.AnchorMessageID {
				continue
			}
			if ctx.Err() != nil {
				return empty, "cancelled"
			}
			_, err := s.RequestChatHistory(ctx, chat.RequestChatHistoryRequest{ChatJID: jid, Count: req.Count, BeforeID: id, Alternate: alternate})
			if err != nil {
				return empty, "request_failed"
			}
			result.Requests++
			wait, cancel := context.WithTimeout(ctx, time.Duration(req.WaitSeconds)*time.Second)
			next, reason := waitForOlder(wait, s, jid, original, poll)
			cancel()
			if reason != "no_progress" {
				return next, reason
			}
		}
	}
	return empty, "no_progress"
}
