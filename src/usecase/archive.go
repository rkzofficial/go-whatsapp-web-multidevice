package usecase

import (
	"context"
	"errors"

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
