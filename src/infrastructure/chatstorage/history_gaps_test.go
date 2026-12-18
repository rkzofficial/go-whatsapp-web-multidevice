package chatstorage

import (
	"testing"
	"time"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
)

func TestHistoryGaps(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *SQLRepository{"sqlite": func(t *testing.T) *SQLRepository { return newTestSQLiteRepository(t) }, "postgres": newPostgresTestRepository} {
		t.Run(name, func(t *testing.T) {
			r := open(t)
			base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for _, c := range []struct{ device, jid string }{{"a", "chat"}, {"b", "chat"}, {"a", "other"}} {
				require.NoError(t, r.StoreChat(&storage.Chat{DeviceID: c.device, JID: c.jid, Name: c.jid, LastMessageTime: base}))
			}
			for _, m := range []struct {
				device, jid, id, kind string
				hour                  int
			}{
				{"a", "chat", "one", "", 0}, {"a", "chat", "call", "call", 1}, {"b", "chat", "two", "", 1}, {"a", "other", "x", "", 1}, {"a", "chat", "two", "", 2}, {"a", "chat", "three", "", 5},
			} {
				require.NoError(t, r.StoreMessage(&storage.Message{DeviceID: m.device, ChatJID: m.jid, ID: m.id, Content: "test", Sender: "s", Timestamp: base.Add(time.Duration(m.hour) * time.Hour), MediaType: m.kind}))
			}
			later, err := r.NextHistoryAnchor(t.Context(), "a", "chat", "one")
			require.NoError(t, err)
			require.Equal(t, "two", later)
			anchors, err := r.MetadataAnchors(t.Context(), "a", "chat", 1, 5, 0)
			require.NoError(t, err)
			require.Equal(t, []string{"three", "two"}, anchors)
			first, err := r.WindowState(t.Context(), "a", "chat", "three", 2)
			require.NoError(t, err)
			require.NoError(t, r.SetMessageStar(t.Context(), "a", "chat", "two", true, time.Now()))
			second, err := r.WindowState(t.Context(), "a", "chat", "three", 2)
			require.NoError(t, err)
			require.NotEqual(t, first, second)
			for offset, want := range []string{"three", "two"} {
				gaps, err := r.HistoryGaps(t.Context(), "a", "chat", 7200, 1, offset)
				require.NoError(t, err)
				require.Len(t, gaps, 1)
				require.Equal(t, want, gaps[0].BeforeID)
				require.Equal(t, int64((3-offset)*3600), gaps[0].Seconds)
			}
			gaps, err := r.HistoryGaps(t.Context(), "a", "chat", 10801, 10, 0)
			require.NoError(t, err)
			require.Empty(t, gaps)
		})
	}
}
