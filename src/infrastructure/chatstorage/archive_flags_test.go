package chatstorage

import (
	"testing"
	"time"

	domain "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
)

func TestSQLiteArchiveFlags(t *testing.T)   { testArchiveFlags(t, newTestSQLiteRepository(t)) }
func TestPostgresArchiveFlags(t *testing.T) { testArchiveFlags(t, newPostgresTestRepository(t)) }

func testArchiveFlags(t *testing.T, r *SQLRepository) {
	now := time.Now().UTC()
	yes := true
	for _, account := range []string{"one", "two"} {
		for _, chat := range []string{"first", "second"} {
			require.NoError(t, r.StoreChat(&domain.Chat{DeviceID: account, JID: chat, LastMessageTime: now}))
			m := &domain.Message{DeviceID: account, ChatJID: chat, ID: "duplicate", Sender: "s", Timestamp: now, Content: "invoice"}
			if account == "one" && chat == "second" {
				m.Starred = &yes
				m.Forwarded = &yes
			}
			require.NoError(t, r.StoreMessage(m))
		}
	}
	flags := &domain.MessageFilter{DeviceID: "one", AcrossChats: true, StarredOnly: true, Limit: 25}
	rows, err := r.GetMessages(flags)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "second", rows[0].ChatJID)
	require.NoError(t, r.SetMessageStar(t.Context(), "one", "second", "duplicate", false, now))
	require.NoError(t, r.SetMessageStar(t.Context(), "one", "second", "duplicate", true, now.Add(-time.Minute)))
	require.NoError(t, r.StoreMessage(&domain.Message{ID: "duplicate", DeviceID: "one", ChatJID: "second", Sender: "s", Timestamp: now, Content: "replay", Starred: &yes}))
	n, err := r.GetFilteredMessageCount(flags)
	require.NoError(t, err)
	require.Zero(t, n)
	flags.StarredOnly = false
	flags.ForwardedOnly = true
	rows, err = r.GetMessages(flags)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, new(false), rows[0].Starred)
	require.Equal(t, new(true), rows[0].Forwarded)
	flags.DeviceID = "two"
	n, err = r.GetFilteredMessageCount(flags)
	require.NoError(t, err)
	require.Zero(t, n)
	ctxRows, err := r.GetMessages(&domain.MessageFilter{DeviceID: "two", ChatJID: "first", AnchorID: "duplicate", Before: 3, After: 3})
	require.NoError(t, err)
	require.Len(t, ctxRows, 1)
	require.Nil(t, ctxRows[0].Starred)
	require.Nil(t, ctxRows[0].Forwarded)
}
