package chatstorage

import (
	"testing"
	"time"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
)

func TestChangesSQLite(t *testing.T)   { testChanges(t, newTestSQLiteRepository(t)) }
func TestChangesPostgres(t *testing.T) { testChanges(t, newPostgresTestRepository(t)) }
func testChanges(t *testing.T, r *SQLRepository) {
	ctx := t.Context()
	start, err := r.MessageChanges(ctx, "a", "", 25)
	require.NoError(t, err)
	require.Equal(t, "beginning", start.Next)
	stamp := time.Now().UTC().Truncate(time.Second)
	for _, device := range []string{"a", "b"} {
		require.NoError(t, r.StoreChat(&storage.Chat{DeviceID: device, JID: "chat", Name: "chat", LastMessageTime: stamp}))
		m := &storage.Message{DeviceID: device, ChatJID: "chat", ID: "one", Sender: "1", Content: "body", Timestamp: stamp}
		require.NoError(t, r.StoreMessage(m))
		require.NoError(t, r.StoreMessage(m))
	}
	first, err := r.MessageChanges(ctx, "a", "beginning", 25)
	require.NoError(t, err)
	require.Len(t, first.Changes, 1)
	require.Equal(t, stamp.Format(time.RFC3339), first.Changes[0].MessageTime)
	_, err = r.MessageChanges(ctx, "b", first.Next, 25)
	require.Error(t, err)
	tx, err := r.db.Begin()
	require.NoError(t, err)
	_, err = tx.Exec("UPDATE messages SET content='rolled back'")
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	m := &storage.Message{DeviceID: "a", ChatJID: "chat", ID: "older", Sender: "2", Content: "old", Timestamp: stamp.Add(-time.Hour)}
	require.NoError(t, r.StoreMessage(m))
	require.NoError(t, r.DeleteMessageByDevice("a", "one", "chat"))
	p, err := r.MessageChanges(ctx, "a", first.Next, 1)
	require.NoError(t, err)
	require.Len(t, p.Changes, 1)
	require.True(t, p.More)
	require.Equal(t, "older", p.Changes[0].MessageID)
	p, err = r.MessageChanges(ctx, "a", p.Next, 1)
	require.NoError(t, err)
	require.Len(t, p.Changes, 1)
	require.False(t, p.More)
	require.Equal(t, "delete", p.Changes[0].Operation)
	snapshot, err := r.MessageChanges(ctx, "a", "", 25)
	require.NoError(t, err)
	require.Equal(t, p.Next, snapshot.Next)
	require.NoError(t, r.PurgeDeviceData("slot", "a"))
	_, err = r.MessageChanges(ctx, "a", p.Next, 25)
	require.Error(t, err)
	fresh, err := r.MessageChanges(ctx, "a", "beginning", 25)
	require.NoError(t, err)
	require.Empty(t, fresh.Changes)
}
