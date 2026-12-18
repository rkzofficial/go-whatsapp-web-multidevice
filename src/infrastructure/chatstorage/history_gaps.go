package chatstorage

import (
	"context"
	"fmt"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
)

// HistoryGaps only reads timestamps and IDs. A pause can be normal inactivity.
// Calculate adjacency before pagination so a page boundary cannot hide a gap.
func (r *SQLRepository) HistoryGaps(ctx context.Context, device, jid string, seconds, limit, offset int) ([]chat.HistoryGap, error) {
	if device == "" || jid == "" || seconds < 1 || limit < 1 || offset < 0 {
		return nil, fmt.Errorf("invalid history gap query")
	}
	var elapsed sqlTemplate = "unixepoch(timestamp) - unixepoch(prev)"
	if r.postgres {
		elapsed = "floor(extract(epoch from timestamp::timestamptz))::bigint - floor(extract(epoch from prev::timestamptz))::bigint"
	}
	query := r.bind(`WITH ordered AS (
 SELECT id,timestamp,lag(id) OVER w AS prev_id,lag(timestamp) OVER w AS prev FROM messages
 WHERE device_id=? AND chat_jid=? AND (media_type IS NULL OR media_type!='call')
 WINDOW w AS (ORDER BY timestamp,id)
 ) SELECT id,CAST(timestamp AS TEXT),prev_id,CAST(prev AS TEXT) FROM ordered WHERE ` + elapsed + ` >= ?
 ORDER BY timestamp DESC,id DESC LIMIT ? OFFSET ?`)
	rows, err := r.db.QueryContext(ctx, query.text, device, jid, seconds, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	gaps := []chat.HistoryGap{}
	for rows.Next() {
		var gap chat.HistoryGap
		var start, end string
		if err = rows.Scan(&gap.BeforeID, &end, &gap.PreviousID, &start); err != nil {
			return nil, err
		}
		a, err := time.Parse(storageTimeLayout, start)
		if err != nil {
			return nil, err
		}
		b, err := time.Parse(storageTimeLayout, end)
		if err != nil {
			return nil, err
		}
		gap.PreviousTime = a.UTC().Format(time.RFC3339)
		gap.BeforeTime = b.UTC().Format(time.RFC3339)
		gap.Seconds = b.Unix() - a.Unix()
		gaps = append(gaps, gap)
	}
	return gaps, rows.Err()
}
