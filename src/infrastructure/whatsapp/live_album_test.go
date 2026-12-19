package whatsapp

import (
	"testing"
	"time"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

func TestLiveGroupAlbumJournal(t *testing.T) {
	quietLog(t)
	repo := eventTestStore(t)
	me := types.NewADJID("15550100000", 0, 2)
	device := me.ToNonAD().String()
	peer := types.NewJID("123456789", types.GroupServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me}}
	ctx := ContextWithDevice(t.Context(), NewDeviceInstance("local", client, repo))
	at := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, repo.StoreChat(&storage.Chat{DeviceID: device, JID: peer.String(), Name: "Fixture group", LastMessageTime: at}))
	write := func(id string, m *waE2E.Message) {
		evt := textEventForTest(id, peer)
		evt.Info.IsGroup = true
		evt.Info.Timestamp = at
		evt.Message = m
		require.NoError(t, StoreMessageEvent(ctx, repo, evt))
	}
	child := func(inner *waE2E.Message) *waE2E.Message {
		return &waE2E.Message{MessageContextInfo: &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{
			AssociationType: waE2E.MessageAssociation_MEDIA_ALBUM.Enum(), ParentMessageKey: &waCommon.MessageKey{ID: new("album")},
		}}, AssociatedChildMessage: &waE2E.FutureProofMessage{Message: inner}}
	}
	write("album", &waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: new(uint32(4)), ExpectedVideoCount: new(uint32(2))}})
	image := child(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: new("caption"), FileLength: new(uint64(123)), ContextInfo: &waE2E.ContextInfo{IsForwarded: new(true), StanzaID: new("quoted")}}})
	write("one", image)
	write("two", child(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}))
	write("three", child(&waE2E.Message{VideoMessage: &waE2E.VideoMessage{}}))
	write("four", child(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}))
	write("five", child(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}))
	video := &waE2E.VideoMessage{FileLength: new(uint64(7500000)), Mimetype: new("video/mp4")}
	wrapped := &waE2E.Message{GroupStatusMentionMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{VideoMessage: video}}}
	write("six", child(wrapped))
	write("standalone", &waE2E.Message{VideoMessage: video})
	write("wrapped", wrapped)
	write("instant", &waE2E.Message{InstantVideoMessage: video})
	write("one", image)
	write("control", &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}, MessageContextInfo: &waE2E.MessageContextInfo{}})
	write("empty", child(nil))
	page, err := repo.MessageChanges(ctx, device, "beginning", 100)
	require.NoError(t, err)
	var ids []string
	for _, event := range page.Changes {
		require.Equal(t, peer.String(), event.ChatJID)
		ids = append(ids, event.MessageID)
	}
	require.Equal(t, []string{"album", "one", "two", "three", "four", "five", "six", "standalone", "wrapped", "instant"}, ids)
	row, err := repo.GetMessageByIDChatAndDevice(device, peer.String(), "one")
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, "caption", row.Content)
	require.Equal(t, "image", row.MediaType)
	second, err := repo.GetMessageByIDChatAndDevice(device, peer.String(), "two")
	require.NoError(t, err)
	require.NotNil(t, second)
	require.NotEqual(t, row.Filename, second.Filename)
	require.Regexp(t, `^image_[a-f0-9]{24}\.jpg$`, row.Filename)
	require.Equal(t, uint64(123), row.FileLength)
	require.Equal(t, new(true), row.Forwarded)
	require.JSONEq(t, `{"album_id":"album","replied_to_id":"quoted"}`, row.ContextMetadata)
	n, err := repo.GetFilteredMessageCount(&storage.MessageFilter{DeviceID: device, ChatJID: peer.String(), Limit: 25})
	require.NoError(t, err)
	require.EqualValues(t, 10, n)
	for _, id := range []string{"six", "standalone", "wrapped", "instant"} {
		saved, err := repo.GetMessageByIDChatAndDevice(device, peer.String(), id)
		require.NoError(t, err)
		require.NotNil(t, saved)
		require.Equal(t, "video", saved.MediaType)
		require.EqualValues(t, 7500000, saved.FileLength)
	}
	require.NotNil(t, wrapped.GetGroupStatusMentionMessage())
}
