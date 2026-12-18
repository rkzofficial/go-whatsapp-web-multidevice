package whatsapp

import (
	"database/sql"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/sqlite"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"path/filepath"
	"testing"
	"time"
)

func TestSyncedCallAndCheckpointAfterReopen(t *testing.T) {
	quietLog(t)
	path := filepath.Join(t.TempDir(), "calls.db")
	open := func() (*sql.DB, storage.IChatStorageRepository) {
		db, err := sql.Open(sqlite.DriverName, path)
		require.NoError(t, err)
		repo := chatstorage.NewStorageRepository(db)
		require.NoError(t, repo.InitializeSchema())
		return db, repo
	}
	db, repo := open()
	me := types.NewADJID("15550100000", 0, 2)
	id := me.ToNonAD().String()
	peer := types.NewJID("15550100001", types.DefaultUserServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me}}
	ctx := ContextWithDevice(t.Context(), NewDeviceInstance("slot", client, repo))
	at := time.Now().UTC().Truncate(time.Second)
	offer := &events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: peer, CallID: "first", CallCreator: peer, Timestamp: at}}
	require.NoError(t, storeIncomingCall(ctx, repo, offer, false))
	start, err := repo.MessageChanges(ctx, id, "beginning", 10)
	require.NoError(t, err)
	require.Len(t, start.Changes, 1)
	require.NoError(t, db.Close())
	db, repo = open()
	defer db.Close()
	slot := NewDeviceInstance("slot", client, repo)
	ctx = ContextWithDevice(t.Context(), slot)
	record := &waSyncAction.CallLogRecord{CallID: new("first"), StartTime: new(at.UnixMilli()), CallCreatorJID: new(peer.String()), IsIncoming: new(true), CallResult: waSyncAction.CallLogRecord_MISSED.Enum(), CallLinkToken: new("secret")}
	handleClientEvent(ctx, slot, client, &events.AppState{SyncActionValue: &waSyncAction.SyncActionValue{CallLogAction: &waSyncAction.CallLogAction{CallLogRecord: record}}})
	page, err := repo.MessageChanges(ctx, id, start.Next, 10)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	require.Equal(t, "call:first", page.Changes[0].MessageID)
	require.NoError(t, processHistorySync(ctx, &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_FULL.Enum(), CallLogRecords: []*waSyncAction.CallLogRecord{record}}, repo, client))
	rows, total, err := repo.GetCallRecords(&storage.CallRecordFilter{DeviceID: id, Limit: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Contains(t, rows[0].CallMetadata, `"outcome":"missed"`)
	require.NotContains(t, rows[0].CallMetadata, "secret")
	require.True(t, rows[0].Timestamp.Equal(at))
	repeat, err := repo.MessageChanges(ctx, id, page.Next, 10)
	require.NoError(t, err)
	require.Empty(t, repeat.Changes)
	msg := textEventForTest("another", peer)
	msg.Message = &waE2E.Message{CallLogMesssage: &waE2E.CallLogMessage{IsVideo: new(true)}}
	require.NoError(t, StoreMessageEvent(ctx, repo, msg))
	row, err := repo.GetMessageByIDChatAndDevice(id, peer.String(), "another")
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, "call", row.MediaType)
	require.NotContains(t, row.CallMetadata, "connected")
}
