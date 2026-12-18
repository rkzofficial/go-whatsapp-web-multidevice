package usecase

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// Local cleanup never leaves a group or sends a delete patch. Only exact
// group IDs can be committed. Recheck age and membership on each invocation.
func (s serviceChat) PruneGroups(ctx context.Context, q chat.PruneRequest) ([]chat.PruneResult, error) {
	slot, _ := whatsapp.DeviceFromContext(ctx)
	device := slot.PairedSender()
	if device == nil || q.Days < 0 || q.Days > 365000 || q.Confirm && len(q.IDs) == 0 {
		return nil, errors.New("expected paired device, valid age and explicit group IDs for deletion")
	}
	selected := map[string]bool{}
	for _, id := range q.IDs {
		if !historyJID.MatchString(id) || !strings.HasSuffix(id, "@g.us") {
			return nil, errors.New("invalid group JID")
		}
		selected[id] = true
	}
	release, ok := device.BeginSend()
	if !ok {
		return nil, errors.New("account changed")
	}
	defer release()
	ctx = whatsapp.ContextWithDevice(ctx, device)
	client := whatsapp.ClientFromContext(ctx)
	now := time.Now()
	cutoff := now.AddDate(0, 0, -q.Days)
	groups, err := client.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	joined := map[string]bool{}
	for _, g := range groups {
		if g != nil {
			joined[g.JID.String()] = true
		}
	}
	rows, err := s.chatStorageRepo.GetChats(&storage.ChatFilter{DeviceID: device.JID()})
	if err != nil {
		return nil, err
	}
	out := []chat.PruneResult{}
	for _, c := range rows {
		if !strings.HasSuffix(c.JID, "@g.us") || len(selected) > 0 && !selected[c.JID] {
			continue
		}
		item := chat.PruneResult{JID: c.JID, Name: c.Name, Last: formatTimestamp(c.LastMessageTime)}
		switch {
		case c.LastMessageTime.IsZero() || c.LastMessageTime.After(cutoff):
			item.Status = "recent_or_unknown"
		case joined[c.JID] && !q.IncludeActive:
			item.Status = "joined"
		case !q.Confirm:
			item.Status = "candidate"
		default:
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if !q.IncludeActive {
				jid, err := types.ParseJID(c.JID)
				if err != nil {
					return out, err
				}
				_, err = client.GetGroupInfo(ctx, jid)
				if !errors.Is(err, whatsmeow.ErrNotInGroup) && !errors.Is(err, whatsmeow.ErrGroupNotFound) {
					item.Status = "membership_unconfirmed"
					break
				}
			}
			if err := s.chatStorageRepo.DeleteChatByDevice(device.JID(), cutoff, now, c.JID); err != nil {
				item.Status = "failed"
			} else {
				item.Status = "local_cleanup_complete"
			}
		}
		if len(selected) > 0 || item.Status == "candidate" {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s serviceChat) PurgeLocal(ctx context.Context, jid, id string, confirm bool) (string, error) {
	device := storageDeviceID(ctx)
	if device == "" || jid == "" || id == "" {
		return "", errors.New("account, chat and message required")
	}
	row, err := s.chatStorageRepo.GetMessageByIDChatAndDevice(device, jid, id)
	if err != nil {
		return "", err
	}
	if row == nil {
		return "absent", nil
	}
	if !confirm {
		return "would_remove_local_message", nil
	}
	if err = s.chatStorageRepo.DeleteMessageByDevice(device, id, jid); err != nil {
		return "", err
	}
	return "local_message_removed", nil
}

func (s serviceChat) RepairHistory(ctx context.Context, q chat.RepairRequest) ([]chat.RepairResult, error) {
	slot, _ := whatsapp.DeviceFromContext(ctx)
	device := slot.PairedSender()
	if device == nil || !historyJID.MatchString(q.JID) || q.Count < 1 || q.Count > 500 || q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Wait < 1 || q.Wait > 60 || q.Seconds < 1 {
		return nil, errors.New("invalid account, chat or repair bounds")
	}
	ctx = whatsapp.ContextWithDevice(ctx, device)
	var ids []string
	switch q.Mode {
	case "gaps":
		gaps, err := s.HistoryGaps(ctx, q.JID, q.Seconds, q.Limit, q.Offset)
		if err != nil {
			return nil, err
		}
		for _, g := range gaps {
			ids = append(ids, g.BeforeID)
		}
	case "metadata":
		var err error
		ids, err = s.chatStorageRepo.MetadataAnchors(ctx, device.JID(), q.JID, q.Count, q.Limit, q.Offset)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("repair mode must be gaps or metadata")
	}
	results := []chat.RepairResult{}
	for _, id := range ids {
		item := chat.RepairResult{Anchor: id, Status: "planned"}
		if !q.Preview {
			if ctx.Err() != nil {
				return results, ctx.Err()
			}
			item = s.repairWindow(ctx, q, id)
		}
		results = append(results, item)
	}
	return results, nil
}

func (s serviceChat) repairWindow(ctx context.Context, q chat.RepairRequest, id string) chat.RepairResult {
	item := chat.RepairResult{Anchor: id, Status: "no_observed_change"}
	device := storageDeviceID(ctx)
	before, err := s.chatStorageRepo.WindowState(ctx, device, q.JID, id, q.Count)
	if err != nil {
		item.Status = "lookup_failed"
		return item
	}
	for attempt := 0; attempt < 2; attempt++ {
		req := chat.RequestChatHistoryRequest{ChatJID: q.JID, Count: q.Count, BeforeID: id, Alternate: attempt > 0}
		if attempt > 0 {
			if strings.HasSuffix(q.JID, "@g.us") {
				break
			}
			client := whatsapp.ClientFromContext(ctx)
			jid, _ := types.ParseJID(q.JID)
			if client == nil || client.Store == nil {
				break
			}
			other, err := counterpartJID(ctx, client.Store.LIDs, jid)
			if err != nil || other.IsEmpty() {
				break
			}
		}
		if _, err := s.RequestChatHistory(ctx, req); err != nil {
			item.Status = "request_failed"
			break
		}
		item.Requests++
		deadline := time.Now().Add(time.Duration(q.Wait) * time.Second)
		for {
			select {
			case <-ctx.Done():
				item.Status = "cancelled"
				return item
			case <-time.After(min(500*time.Millisecond, time.Until(deadline))):
			}
			after, err := s.chatStorageRepo.WindowState(ctx, device, q.JID, id, q.Count)
			if err != nil {
				item.Status = "lookup_failed"
				return item
			}
			if after != before {
				item.Status = "window_changed"
				return item
			}
			if !time.Now().Before(deadline) {
				break
			}
		}
	}
	return item
}
