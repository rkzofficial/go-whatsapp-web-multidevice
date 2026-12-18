//go:build sqlite_fts5 || purego

package chatstorage

import (
	"fmt"
	domain "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestMuseTrigram(t *testing.T) {
	r := newTestSQLiteRepository(t)
	now := time.Now().UTC()
	for _, account := range []string{"one", "two"} {
		require.NoError(t, r.StoreChat(&domain.Chat{DeviceID: account, JID: "group", LastMessageTime: now}))
		require.NoError(t, r.StoreMessage(&domain.Message{DeviceID: account, ChatJID: "group", ID: "dup", Sender: "member", Timestamp: now, Content: `50%_OFF "quote" OR invoice 日本語`}))
	}
	check := func(q string, want int) {
		t.Helper()
		f := &domain.MessageFilter{AcrossChats: true, DeviceID: "one", Search: q, Limit: 25}
		n, err := r.GetFilteredMessageCount(f)
		require.NoError(t, err, q)
		require.EqualValues(t, want, n, q)
		rows, err := r.GetMessages(f)
		require.NoError(t, err)
		require.Len(t, rows, want)
		for _, row := range rows {
			require.Equal(t, "one", row.DeviceID)
		}
	}
	for _, enabled := range []bool{false, true, true} {
		require.NoError(t, r.ConfigureSearch(enabled))
		for _, q := range []string{"o", "OR", "%_o", "日本語", "VOI", `"quote" OR`, `ff "`} {
			check(q, 1)
		}
		check("missing OR invoice", 0)
	}
	m := &domain.Message{DeviceID: "one", ChatJID: "group", ID: "fresh", Timestamp: now, Sender: "member", Content: "first version"}
	require.NoError(t, r.StoreMessage(m))
	check("first", 1)
	m.Content = "second version"
	require.NoError(t, r.StoreMessage(m))
	check("first", 0)
	check("second", 1)
	require.NoError(t, r.DeleteMessageByDevice("one", "fresh", "group"))
	check("version", 0)
	// Simulate offline index damage and verify recovery on initialization.
	_, err := r.db.Exec("INSERT INTO muse_search_v1(muse_search_v1) VALUES ('delete-all')")
	require.NoError(t, err)
	require.NoError(t, r.ConfigureSearch(true))
	check("invoice", 1)
	require.NoError(t, r.ConfigureSearch(false))
	check("invoice", 1)
	var objects int
	require.NoError(t, r.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'muse_search_%'").Scan(&objects))
	require.Zero(t, objects)
}

func BenchmarkMuseArchive(b *testing.B) {
	r := newTestSQLiteRepository(b)
	now := time.Now().UTC()
	require.NoError(b, r.StoreChat(&domain.Chat{DeviceID: "one", JID: "chat", LastMessageTime: now}))
	rows := make([]*domain.Message, 10000)
	for i := range rows {
		text := fmt.Sprintf("Please review the project notes for item %d", i)
		if i%1000 == 0 {
			text += " invoice"
		}
		rows[i] = &domain.Message{DeviceID: "one", ChatJID: "chat", ID: fmt.Sprint(i), Timestamp: now, Sender: "member", Content: text}
	}
	require.NoError(b, r.StoreMessagesBatch(rows))
	for _, enabled := range []bool{false, true} {
		require.NoError(b, r.ConfigureSearch(enabled))
		b.Run(fmt.Sprintf("fts5=%v", enabled), func(b *testing.B) {
			f := &domain.MessageFilter{AcrossChats: true, DeviceID: "one", Search: "invoice", Limit: 25}
			for b.Loop() {
				page, err := r.GetMessages(f)
				if err != nil || len(page) != 10 {
					b.Fatal(err, len(page))
				}
				total, err := r.GetFilteredMessageCount(f)
				if err != nil || total != 10 {
					b.Fatal(err, total)
				}
			}
		})
	}
}
