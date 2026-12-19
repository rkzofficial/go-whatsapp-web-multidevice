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
	require.Equal(t, "message", first.Changes[0].ChangeKind)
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
	require.Equal(t, "delete", p.Changes[0].ChangeKind)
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

func TestRelatedChangesSQLite(t *testing.T)   { testRelatedChanges(t, newTestSQLiteRepository(t)) }
func TestRelatedChangesPostgres(t *testing.T) { testRelatedChanges(t, newPostgresTestRepository(t)) }
func testRelatedChanges(t *testing.T, r *SQLRepository) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	for _, jid := range []string{"one", "two"} {
		require.NoError(t, r.StoreChat(&storage.Chat{DeviceID: "a", JID: jid, Name: jid, LastMessageTime: now}))
		require.NoError(t, r.StoreMessage(&storage.Message{DeviceID: "a", ChatJID: jid, ID: "shared", Sender: "sender", Timestamp: now, Content: "test"}))
	}
	require.NoError(t, r.UpsertPollDefinition(&storage.PollDefinition{DeviceID: "a", ChatJID: "one", PollMessageID: "shared", Question: "Q", Options: []storage.PollOption{{Name: "yes", Hash: "choice"}}}))
	start, err := r.MessageChanges(ctx, "a", "", 25)
	require.NoError(t, err)
	reaction := &storage.Reaction{DeviceID: "a", ChatJID: "one", MessageID: "shared", ReactorJID: "sender", Emoji: "👍", Timestamp: now}
	require.NoError(t, r.StoreReaction(reaction))
	require.NoError(t, r.StoreReaction(reaction))
	rows, err := r.GetMessages(&storage.MessageFilter{DeviceID: "a", AcrossChats: true, Search: "test", Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		if row.ChatJID == "one" {
			require.Len(t, row.Reactions, 1)
		} else {
			require.Empty(t, row.Reactions)
		}
	}
	reaction.Emoji = ""
	require.NoError(t, r.StoreReaction(reaction))
	require.NoError(t, r.StoreReaction(reaction))
	for range 2 {
		require.NoError(t, r.ObserveVote(ctx, "a", "one", "shared", "sender", 1, []string{"choice"}))
	}
	for range 2 {
		require.NoError(t, r.ObserveVote(ctx, "a", "one", "shared", "sender", 2, nil))
	}
	page, err := r.MessageChanges(ctx, "a", start.Next, 25)
	require.NoError(t, err)
	require.Len(t, page.Changes, 4)
	for i, c := range page.Changes {
		require.Equal(t, []string{"reaction", "reaction", "poll_vote", "poll_vote"}[i], c.ChangeKind)
		require.Equal(t, "one", c.ChatJID)
		require.Equal(t, "shared", c.MessageID)
		require.Equal(t, "upsert", c.Operation)
		require.Equal(t, now.Format(time.RFC3339), c.MessageTime)
	}
}
