package whatsapp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/call"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
)

func setCallLog(row *storage.Message, id, source, outcome string, video *bool, duration *int64) {
	meta := call.CallMetadata{Source: source, CallID: id, Outcome: strings.ToLower(outcome), Video: video, Duration: duration}
	if strings.HasSuffix(row.ChatJID, "@"+types.GroupServer) {
		meta.GroupJID = row.ChatJID
	}
	data, _ := json.Marshal(meta)
	row.CallMetadata = string(data)
	row.MediaType = "call"
	row.Content = "Call log"
	if meta.Outcome != "" {
		row.Content += " (" + meta.Outcome + ")"
	}
}

// A call offer reports ringing. Synced results take precedence over lifecycle signals.
// Never store the call-link token or guess a peer from a multi-party roster.
func storeSyncedCall(ctx context.Context, repo storage.IChatStorageRepository, client *whatsmeow.Client, record *waSyncAction.CallLogRecord) {
	if record.GetCallID() == "" || record.GetStartTime() <= 0 || record.IsIncoming == nil || client == nil || client.Store == nil {
		return
	}
	device := StorageDeviceID(ctx, client)
	if device == "" {
		return
	}
	person := func(raw string) string {
		jid, err := types.ParseJID(raw)
		if err != nil || jid.User == "" || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer) {
			return ""
		}
		if jid.ToNonAD() == client.Store.GetLID().ToNonAD() {
			return device
		}
		return NormalizeJIDFromLID(ctx, jid, client).ToNonAD().String()
	}
	creator := person(record.GetCallCreatorJID())
	peer := creator
	if group := record.GetGroupJID(); group != "" {
		jid, err := types.ParseJID(group)
		if err != nil || jid.User == "" || jid.Server != types.GroupServer {
			return
		}
		peer = jid.String()
	} else if !record.GetIsIncoming() {
		peer = ""
		for _, p := range record.GetParticipants() {
			id := person(p.GetUserJID())
			if id == "" || id == device {
				continue
			}
			if peer != "" && id != peer {
				return
			}
			peer = id
		}
	}
	if peer == "" || peer == device {
		return
	}
	if !record.GetIsIncoming() {
		creator = device
	}
	if creator == "" {
		return
	}
	stamp := record.GetStartTime()
	for stamp >= 100000000000 {
		stamp /= 1000
	}
	at := time.Unix(stamp, 0).UTC()
	row := &storage.Message{DeviceID: device, ChatJID: peer, Sender: creator, ID: "call:" + record.GetCallID(), IsFromMe: !record.GetIsIncoming(), Timestamp: at}
	outcome := ""
	if record.CallResult != nil {
		outcome = record.GetCallResult().String()
	}
	setCallLog(row, record.GetCallID(), "sync", outcome, record.IsVideo, record.Duration)
	existing, err := repo.GetChatByDeviceContext(ctx, device, peer)
	if err == nil && existing == nil {
		err = repo.StoreChatContext(ctx, &storage.Chat{DeviceID: device, JID: peer, Name: peer, LastMessageTime: at})
	}
	if err == nil {
		err = repo.StoreMessage(row)
	}
	if err != nil {
		log.Warnf("Unable to store synced call log")
	}
}
