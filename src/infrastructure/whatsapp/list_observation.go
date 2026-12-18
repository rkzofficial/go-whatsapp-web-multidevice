package whatsapp

import (
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"go.mau.fi/whatsmeow/types/events"
)

func listObservation(raw any) (chat.ListObservation, bool) {
	var item chat.ListObservation
	switch e := raw.(type) {
	case *events.LabelEdit:
		if e.Action == nil || e.Action.Name == nil && !e.Action.GetDeleted() {
			return item, false
		}
		item = chat.ListObservation{ID: e.LabelID, Name: e.Action.GetName(), Color: e.Action.GetColor(), Removed: e.Action.GetDeleted(), ObservedMS: e.Timestamp.UnixMilli()}
	case *events.LabelAssociationChat:
		if e.Action == nil || e.Action.Labeled == nil || e.JID.IsEmpty() {
			return item, false
		}
		item = chat.ListObservation{ID: e.LabelID, ChatJID: e.JID.ToNonAD().String(), Removed: !e.Action.GetLabeled(), ObservedMS: e.Timestamp.UnixMilli()}
	case *events.LabelAssociationMessage:
		if e.Action == nil || e.Action.Labeled == nil || e.JID.IsEmpty() || e.MessageID == "" {
			return item, false
		}
		item = chat.ListObservation{ID: e.LabelID, ChatJID: e.JID.ToNonAD().String(), MessageID: e.MessageID, Removed: !e.Action.GetLabeled(), ObservedMS: e.Timestamp.UnixMilli()}
	}
	return item, item.ID != "" && item.ObservedMS > 0
}
