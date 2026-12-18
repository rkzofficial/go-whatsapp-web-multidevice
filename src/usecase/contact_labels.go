package usecase

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/pagination"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
)

var labelJID = regexp.MustCompile(`^[0-9]+@(s\.whatsapp\.net|lid)$`)

func (s serviceChat) ChangeContactLabel(ctx context.Context, req chat.LabelRequest) error {
	req.Value = strings.TrimSpace(req.Value)
	if !labelJID.MatchString(req.JID) || (req.Kind != "alias" && req.Kind != "tag") || (req.Value == "" && !(req.Remove && req.Kind == "alias")) || utf8.RuneCountInString(req.Value) > 128 || strings.IndexFunc(req.Value, unicode.IsControl) >= 0 {
		return errors.New("provide a person JID and a valid local alias or tag")
	}
	slot, _ := whatsapp.DeviceFromContext(ctx)
	paired := slot.PairedSender()
	if paired == nil {
		return errors.New("a paired account is required")
	}
	release, ok := paired.BeginSend()
	if !ok {
		return errors.New("account changed")
	}
	defer release()
	return s.chatStorageRepo.ChangeContactLabel(ctx, paired.JID(), req)
}

func (s serviceChat) ContactLabels(ctx context.Context, query chat.LabelQuery) (pagination.Page[chat.ContactLabel], error) {
	var empty pagination.Page[chat.ContactLabel]
	device := storageDeviceID(ctx)
	if device == "" || query.JID != "" && !labelJID.MatchString(query.JID) {
		return empty, errors.New("invalid device or person JID")
	}
	if err := validations.ValidatePage(&query.Limit, query.Offset); err != nil {
		return empty, err
	}
	labels, err := s.chatStorageRepo.ContactLabels(device, query.JID)
	if err != nil {
		return empty, err
	}
	q := strings.ToLower(strings.TrimSpace(query.Search))
	matches := labels[:0]
	for _, item := range labels {
		if strings.Contains(strings.ToLower(item.Value), q) || strings.Contains(item.JID, q) {
			matches = append(matches, item)
		}
	}
	return pagination.Slice(matches, query.Limit, query.Offset), nil
}
