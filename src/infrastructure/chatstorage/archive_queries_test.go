package chatstorage

import (
	"testing"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
)

func TestArchiveSQLite(t *testing.T)   { testArchive(t, newTestSQLiteRepository(t)) }
func TestArchivePostgres(t *testing.T) { testArchive(t, newPostgresTestRepository(t)) }
func testArchive(t *testing.T, r *SQLRepository) {
	ctx := t.Context()
	for _, device := range []string{"a", "b"} {
		for _, jid := range []string{"first", "second"} {
			require.NoError(t, r.UpsertPollDefinition(&storage.PollDefinition{DeviceID: device, ChatJID: jid, PollMessageID: "same", Question: device + jid, Options: []storage.PollOption{{Name: "yes", Hash: "private"}}}))
		}
		require.NoError(t, r.StoreChat(&storage.Chat{DeviceID: device, JID: "first", Name: "first", LastMessageTime: time.Now()}))
		require.NoError(t, r.StoreMessage(&storage.Message{DeviceID: device, ChatJID: "first", ID: "same", Sender: "1", Content: "body", Timestamp: time.Now()}))
		require.NoError(t, r.storeMessageEditExec(r.db, &storage.MessageEdit{DeviceID: device, ChatJID: "first", OriginalMessageID: "same", EditEventID: "E", PreviousContent: device, NewContent: "body"}))
		for _, item := range []chat.ListObservation{
			{ID: "x", Name: device, ObservedMS: 1}, {ID: "x", ChatJID: "first", ObservedMS: 1},
			{ID: "x", ChatJID: "first", MessageID: "m", ObservedMS: 5, Removed: true},
			{ID: "x", ChatJID: "first", MessageID: "m", ObservedMS: 2},
		} {
			require.NoError(t, r.ObserveList(ctx, device, item))
		}
	}
	q := chat.ArchiveQuery{ChatJID: "first", MessageID: "same", Limit: 10}
	require.NoError(t, r.ObserveVote(ctx, "a", "first", "same", "v", 10, []string{"private", "private", "unrecognized"}))
	require.NoError(t, r.ObserveVote(ctx, "b", "first", "same", "other", 11, []string{"private"}))
	polls, err := r.StoredPolls(ctx, "a", q)
	require.NoError(t, err)
	require.Len(t, polls, 1)
	require.Equal(t, "afirst", polls[0].Question)
	require.Equal(t, []string{"yes"}, polls[0].Options)
	require.Len(t, polls[0].Results.Voters, 1)
	require.Equal(t, 1, polls[0].Results.Counts["yes"])
	require.Equal(t, []string{"unrecognized"}, polls[0].Results.Voters[0].Unknown)
	require.NoError(t, r.ObserveVote(ctx, "a", "first", "same", "v", 11, nil))
	require.NoError(t, r.ObserveVote(ctx, "a", "first", "same", "v", 10, []string{"private"}))
	polls, err = r.StoredPolls(ctx, "a", q)
	require.NoError(t, err)
	require.Empty(t, polls[0].Results.Voters)
	edits, err := r.StoredEdits(ctx, "b", q)
	require.NoError(t, err)
	require.Len(t, edits, 1)
	require.Equal(t, "b", edits[0].Before)
	q.ChatJID = "second"
	edits, err = r.StoredEdits(ctx, "b", q)
	require.NoError(t, err)
	require.Empty(t, edits)
	q = chat.ArchiveQuery{Limit: 10, LabelID: "x"}
	members, err := r.ObservedLists(ctx, "b", q)
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.Empty(t, members[0].MessageID)
	require.NoError(t, r.ObserveList(ctx, "b", chat.ListObservation{ID: "x", Removed: true, ObservedMS: 10}))
	members, err = r.ObservedLists(ctx, "b", q)
	require.NoError(t, err)
	require.Empty(t, members)
	q.LabelID = ""
	labels, err := r.ObservedLists(ctx, "a", q)
	require.NoError(t, err)
	require.Len(t, labels, 1)
	require.Equal(t, "a", labels[0].Name)
	require.NoError(t, r.PurgeDeviceData("slot", "a"))
	labels, err = r.ObservedLists(ctx, "a", q)
	require.NoError(t, err)
	require.Empty(t, labels)
}
