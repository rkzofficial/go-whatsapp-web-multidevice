package whatsapp

import (
	"testing"
	"time"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestLiveFlagSearch(t *testing.T) {
	quietLog(t)
	repo := eventTestStore(t)
	me := types.NewADJID("15550100000", 0, 2)
	peer := types.NewJID("15550100001", types.DefaultUserServer)
	lid := types.NewJID("123", types.HiddenUserServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me, LID: lid}}
	slot := NewDeviceInstance("slot", client, repo)
	ctx := ContextWithDevice(t.Context(), slot)
	device := me.ToNonAD().String()
	ids := func(stars bool) []string {
		f := &storage.MessageFilter{DeviceID: device, AcrossChats: true, StarredOnly: stars, ForwardedOnly: !stars, Limit: 25}
		rows, err := repo.GetMessages(f)
		require.NoError(t, err)
		var out []string
		for _, row := range rows {
			out = append(out, row.ID)
		}
		return out
	}
	for id, ci := range map[string]*waE2E.ContextInfo{
		"plain": {}, "flag": {IsForwarded: new(true)}, "score": {ForwardingScore: new(uint32(1))},
	} {
		evt := textEventForTest(id, peer)
		evt.Info.Sender = peer
		evt.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: new("sample"), ContextInfo: ci}}
		require.NoError(t, StoreMessageEvent(ctx, repo, evt))
	}
	// Exercise the outbound builder and persistence without a network client.
	out, err := utils.BuildForwardMessageFromStorage(&storage.Message{Content: "sample"}, utils.ForwardBuildOptions{})
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, StoreSentMessage(ctx, repo, "out", device, peer.String(), "sample", now, out))
	require.ElementsMatch(t, []string{"flag", "score", "out"}, ids(false))
	require.Empty(t, ids(true))
	star := func(value bool, at time.Time) {
		handleClientEvent(ctx, slot, client, &events.Star{ChatJID: peer, MessageID: "flag", Timestamp: at, Action: &waSyncAction.StarAction{Starred: &value}})
	}
	star(true, now)
	require.Equal(t, []string{"flag"}, ids(true))
	star(false, now.Add(time.Second))
	star(true, now)
	require.Empty(t, ids(true))
	require.ElementsMatch(t, []string{"flag", "score", "out"}, ids(false))

	require.NoError(t, StoreSentMessage(ctx, repo, "self", device, device, "sample", now, &waE2E.Message{Conversation: new("sample")}))
	handleClientEvent(ctx, slot, client, &events.Star{ChatJID: lid, MessageID: "self", Timestamp: now, Action: &waSyncAction.StarAction{Starred: new(true)}})
	require.Equal(t, []string{"self"}, ids(true))
}
