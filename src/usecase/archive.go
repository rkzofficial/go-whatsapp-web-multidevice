package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
)

func archiveAccount(ctx context.Context, q chat.ArchiveQuery) (string, error) {
	device := storageDeviceID(ctx)
	if device == "" || q.Limit < 1 || q.Limit > 100 || q.Offset < 0 {
		return "", errors.New("expected an account, limit 1-100 and nonnegative offset")
	}
	return device, nil
}
func (s serviceChat) StoredPolls(ctx context.Context, q chat.ArchiveQuery) ([]chat.StoredPoll, error) {
	device, err := archiveAccount(ctx, q)
	if err != nil {
		return nil, err
	}
	return s.chatStorageRepo.StoredPolls(ctx, device, q)
}
func (s serviceChat) StoredEdits(ctx context.Context, q chat.ArchiveQuery) ([]chat.StoredEdit, error) {
	device, err := archiveAccount(ctx, q)
	if err != nil {
		return nil, err
	}
	return s.chatStorageRepo.StoredEdits(ctx, device, q)
}
func (s serviceChat) ObservedLists(ctx context.Context, q chat.ArchiveQuery) ([]chat.ListObservation, error) {
	device, err := archiveAccount(ctx, q)
	if err != nil {
		return nil, err
	}
	return s.chatStorageRepo.ObservedLists(ctx, device, q)
}

// Resolve the storage account once so a long poll cannot cross a re-pairing.
func (s serviceChat) MessageChanges(ctx context.Context, since string, limit, wait int) (chat.ChangePage, error) {
	device, err := archiveAccount(ctx, chat.ArchiveQuery{Limit: limit})
	if err != nil {
		return chat.ChangePage{}, err
	}
	if wait < 0 || wait > 60 {
		return chat.ChangePage{}, errors.New("wait must be between 0 and 60 seconds")
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		page, err := s.chatStorageRepo.MessageChanges(ctx, device, since, limit)
		if err != nil || len(page.Changes) > 0 || since == "" || time.Until(deadline) <= 0 {
			return page, err
		}
		select {
		case <-ctx.Done():
			return chat.ChangePage{}, ctx.Err()
		case <-time.After(min(time.Second, time.Until(deadline))):
		}
	}
}

// WaitMessages consumes the account feed through the last examined record.
// Keep a separate checkpoint for each chat filter.
func (s serviceChat) WaitMessages(ctx context.Context, ids []string, since string, seconds int, incomingOnly bool) (chat.ChangePage, error) {
	device := storageDeviceID(ctx)
	if device == "" || len(ids) == 0 || seconds < 1 || seconds > 60 {
		return chat.ChangePage{}, errors.New("expected account, chats and a 1-60 second wait")
	}
	selected := map[string]bool{}
	for _, id := range ids {
		if !historyJID.MatchString(id) && id != "status@broadcast" {
			return chat.ChangePage{}, errors.New("use full chat JIDs")
		}
		selected[id] = true
	}
	if since == "" {
		initial, err := s.chatStorageRepo.MessageChanges(ctx, device, "", 1)
		if err != nil {
			return chat.ChangePage{}, err
		}
		since = initial.Next
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		page, err := s.chatStorageRepo.MessageChanges(ctx, device, since, 100)
		if err != nil {
			return chat.ChangePage{}, err
		}
		matches := page.Changes[:0]
		for _, c := range page.Changes {
			if !selected[c.ChatJID] || c.Operation != "upsert" {
				continue
			}
			if incomingOnly {
				row, err := s.chatStorageRepo.GetMessageByIDChatAndDevice(device, c.ChatJID, c.MessageID)
				if err != nil {
					return chat.ChangePage{}, err
				}
				if row == nil || row.IsFromMe {
					continue
				}
			}
			matches = append(matches, c)
		}
		page.Changes = matches
		if len(matches) > 0 || time.Now().After(deadline) {
			return page, nil
		}
		since = page.Next
		if page.More {
			continue
		}
		select {
		case <-ctx.Done():
			return chat.ChangePage{}, ctx.Err()
		case <-time.After(min(time.Second, time.Until(deadline))):
		}
	}
}
