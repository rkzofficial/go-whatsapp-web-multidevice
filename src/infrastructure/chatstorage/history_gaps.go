package chatstorage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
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

// A request returns messages older than the anchor. Use the newest row in
// each overlapping block to cover the next count existing messages.
func (r *SQLRepository) MetadataAnchors(ctx context.Context, device, jid string, count, limit, offset int) ([]string, error) {
	if device == "" || jid == "" || count < 1 || limit < 1 || offset < 0 {
		return nil, fmt.Errorf("invalid metadata scope")
	}
	query := r.bind(`WITH numbered AS (
 SELECT id,ROW_NUMBER() OVER(ORDER BY timestamp DESC,id DESC)-1 AS n,
 CASE WHEN starred IS NULL OR forwarded IS NULL THEN 1 ELSE 0 END AS missing
 FROM messages WHERE device_id=? AND chat_jid=? AND COALESCE(media_type,'')!='call'
 ) SELECT a.id FROM numbered a JOIN numbered b ON a.n=((b.n-1)/?)*?
 WHERE b.n>0 AND b.missing=1 GROUP BY a.n,a.id ORDER BY a.n LIMIT ? OFFSET ?`)
	rows, err := r.db.QueryContext(ctx, query.text, device, jid, count, count, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Hash only IDs and metadata in the requested range. New chat traffic must
// not look like successful historical recovery.
func (r *SQLRepository) WindowState(ctx context.Context, device, jid, id string, count int) (string, error) {
	if device == "" || jid == "" || id == "" || count < 1 {
		return "", fmt.Errorf("invalid window scope")
	}
	query := r.bind(`SELECT id,starred,forwarded,context_metadata FROM messages
 WHERE device_id=? AND chat_jid=? AND COALESCE(media_type,'')!='call'
 AND (timestamp,id)<(SELECT timestamp,id FROM messages WHERE device_id=? AND chat_jid=? AND id=?)
 ORDER BY timestamp DESC,id DESC LIMIT ?`)
	rows, err := r.db.QueryContext(ctx, query.text, device, jid, device, jid, id, count)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	enc := json.NewEncoder(h)
	for rows.Next() {
		var row string
		var star, forward sql.NullBool
		var metadata sql.NullString
		if err := rows.Scan(&row, &star, &forward, &metadata); err != nil {
			return "", err
		}
		if err := enc.Encode([]any{row, star, forward, metadata}); err != nil {
			return "", err
		}
	}
	return string(h.Sum(nil)), rows.Err()
}

func (r *SQLRepository) NextHistoryAnchor(ctx context.Context, device, jid, id string) (string, error) {
	var next string
	err := r.bind(`SELECT id FROM messages WHERE device_id=? AND chat_jid=? AND COALESCE(media_type,'')!='call'
 AND (timestamp,id)>(SELECT timestamp,id FROM messages WHERE device_id=? AND chat_jid=? AND id=?)
 ORDER BY timestamp,id LIMIT 1`).rowContext(ctx, r.db, device, jid, device, jid, id).Scan(&next)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return next, err
}
