package usecase

import (
	"context"
	"encoding/json"
	"errors"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	message "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func selection(row *storage.Message, id string) (*waE2E.Message, string, error) {
	var meta struct {
		Choices []utils.ReplyChoice `json:"choices"`
	}
	if row == nil || row.IsFromMe || row.Sender == "" || row.ID == "" || id == "" || json.Unmarshal([]byte(row.ContextMetadata), &meta) != nil {
		return nil, "", errors.New("expected an incoming message with stored choices")
	}
	var opt utils.ReplyChoice
	for _, c := range meta.Choices {
		if c.ID == id {
			if opt.ID != "" {
				return nil, "", errors.New("ambiguous choice ID")
			}
			opt = c
		}
	}
	if opt.Title == "" || opt.Index < 0 {
		return nil, "", errors.New("unknown choice")
	}
	ci := &waE2E.ContextInfo{StanzaID: &row.ID, Participant: &row.Sender}
	msg := &waE2E.Message{}
	switch opt.Kind {
	case "template":
		msg.TemplateButtonReplyMessage = &waE2E.TemplateButtonReplyMessage{SelectedID: &id, SelectedDisplayText: &opt.Title, SelectedIndex: new(uint32(opt.Index)), ContextInfo: ci}
	case "list":
		msg.ListResponseMessage = &waE2E.ListResponseMessage{Title: &opt.Title, ListType: waE2E.ListResponseMessage_SINGLE_SELECT.Enum(), SingleSelectReply: &waE2E.ListResponseMessage_SingleSelectReply{SelectedRowID: &id}, ContextInfo: ci}
	case "button":
		msg.ButtonsResponseMessage = &waE2E.ButtonsResponseMessage{SelectedButtonID: &id, Response: &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: opt.Title}, Type: waE2E.ButtonsResponseMessage_DISPLAY_TEXT.Enum(), ContextInfo: ci}
	case "quick_reply", "single_select":
		params := map[string]string{"id": id}
		if opt.Kind == "quick_reply" {
			params["display_text"] = opt.Title
		}
		data, _ := json.Marshal(params)
		flow := &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage{Name: &opt.Kind, ParamsJSON: new(string(data)), Version: new(int32(3))}
		msg.InteractiveResponseMessage = &waE2E.InteractiveResponseMessage{ContextInfo: ci, Body: &waE2E.InteractiveResponseMessage_Body{Text: &opt.Title}, InteractiveResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage_{NativeFlowResponseMessage: flow}}
	default:
		return nil, "", errors.New("unsupported reply control")
	}
	return msg, opt.Title, nil
}

func (s serviceMessage) SelectReply(ctx context.Context, phone, id, choice string) (message.GenericResponse, error) {
	var out message.GenericResponse
	parsed, err := utils.ParseJID(phone)
	if err != nil || !historyJID.MatchString(parsed.String()) || id == "" || choice == "" {
		return out, errors.New("expected chat, message and choice IDs")
	}
	slot, _ := whatsapp.DeviceFromContext(ctx)
	device := slot.PairedSender()
	if device == nil {
		return out, errors.New("paired account required")
	}
	release, ok := device.BeginSend()
	if !ok {
		return out, errors.New("account changed")
	}
	defer release()
	ctx = whatsapp.ContextWithDevice(ctx, device)
	client := whatsapp.ClientFromContext(ctx)
	jid, err := s.validateJID(client, phone)
	if err != nil {
		return out, err
	}
	if jid.ToNonAD() != parsed.ToNonAD() && parsed.Server != types.HiddenUserServer {
		return out, errors.New("recipient mismatch")
	}
	row, err := s.storedMessageForAction(ctx, parsed, id)
	if err != nil {
		return out, err
	}
	msg, title, err := selection(row, choice)
	if err != nil {
		return out, err
	}
	sent, err := s.sendMessage(ctx, client, jid, msg)
	if err != nil {
		return out, err
	}
	out.MessageID = sent.ID
	out.Status = "Selection sent"
	if store, ok := s.chatStorageRepo.(storage.SentMessageStore); ok {
		if err := whatsapp.StoreSentMessage(ctx, store, sent.ID, device.JID(), jid.String(), title, sent.Timestamp, msg); err != nil {
			out.Status = "Selection sent, local storage incomplete"
		}
	}
	return out, nil
}
