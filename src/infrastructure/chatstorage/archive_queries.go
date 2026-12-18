package chatstorage

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
)

const observedListsMigration = `
CREATE TABLE muse_lists (
 device_id TEXT NOT NULL, label_id TEXT NOT NULL,
 chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
 name TEXT NOT NULL, color INTEGER NOT NULL,
 removed BOOLEAN NOT NULL, observed_ms BIGINT NOT NULL,
 PRIMARY KEY(device_id,label_id,chat_jid,message_id)
);`

// An empty chat identifies the list definition. Keep removals so a delayed
// full sync cannot resurrect a deleted list or an old association.
func (r *SQLRepository) ObserveList(ctx context.Context, device string, item chat.ListObservation) error {
	if device == "" || item.ID == "" || item.ObservedMS <= 0 || item.ChatJID == "" && item.MessageID != "" {
		return errors.New("invalid list observation")
	}
	_, err := r.bind(`INSERT INTO muse_lists(device_id,label_id,chat_jid,message_id,name,color,removed,observed_ms)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(device_id,label_id,chat_jid,message_id)
 DO UPDATE SET name=excluded.name,color=excluded.color,removed=excluded.removed,observed_ms=excluded.observed_ms
 WHERE excluded.observed_ms>muse_lists.observed_ms OR
 (excluded.observed_ms=muse_lists.observed_ms AND excluded.removed AND NOT muse_lists.removed)`).execContext(ctx, r.db, device, item.ID, item.ChatJID, item.MessageID, item.Name, item.Color, item.Removed, item.ObservedMS)
	return err
}

func (r *SQLRepository) ObservedLists(ctx context.Context, device string, q chat.ArchiveQuery) ([]chat.ListObservation, error) {
	if device == "" {
		return nil, errors.New("missing account")
	}
	query := sqlTemplate(`SELECT label_id,name,color,chat_jid,message_id,observed_ms FROM muse_lists l WHERE device_id=? AND NOT removed`)
	args := []any{device}
	if q.LabelID == "" {
		query += " AND chat_jid=''"
	} else {
		query += ` AND label_id=? AND chat_jid<>'' AND EXISTS(SELECT 1 FROM muse_lists d WHERE d.device_id=l.device_id AND d.label_id=l.label_id AND d.chat_jid='' AND NOT d.removed)`
		args = append(args, q.LabelID)
	}
	rows, err := r.db.QueryContext(ctx, r.bind(query+" ORDER BY label_id,chat_jid,message_id LIMIT ? OFFSET ?").text, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chat.ListObservation{}
	for rows.Next() {
		var v chat.ListObservation
		if err := rows.Scan(&v.ID, &v.Name, &v.Color, &v.ChatJID, &v.MessageID, &v.ObservedMS); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *SQLRepository) StoredPolls(ctx context.Context, device string, q chat.ArchiveQuery) ([]chat.StoredPoll, error) {
	if device == "" || q.MessageID != "" && q.ChatJID == "" {
		return nil, errors.New("missing poll scope")
	}
	query := sqlTemplate("SELECT chat_jid,poll_message_id,question,options_json,selectable_option_count,version FROM poll_definitions WHERE device_id=?")
	args := []any{device}
	if q.ChatJID != "" {
		query += " AND chat_jid=?"
		args = append(args, q.ChatJID)
	}
	if q.MessageID != "" {
		query += " AND poll_message_id=?"
		args = append(args, q.MessageID)
	}
	rows, err := r.db.QueryContext(ctx, r.bind(query+" ORDER BY updated_at DESC,chat_jid,poll_message_id LIMIT ? OFFSET ?").text, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chat.StoredPoll{}
	var opts []storage.PollOption
	for rows.Next() {
		var p chat.StoredPoll
		var raw string
		if err := rows.Scan(&p.ChatJID, &p.MessageID, &p.Question, &raw, &p.Selectable, &p.Version); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &opts); err != nil {
			return nil, err
		}
		for _, opt := range opts {
			p.Options = append(p.Options, opt.Name)
		}
		out = append(out, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 1 && q.MessageID != "" {
		out[0].Results, err = r.pollResults(ctx, device, q, opts)
	}
	return out, err
}

func (r *SQLRepository) StoredEdits(ctx context.Context, device string, q chat.ArchiveQuery) ([]chat.StoredEdit, error) {
	if device == "" || q.ChatJID == "" || q.MessageID == "" {
		return nil, errors.New("missing edit scope")
	}
	query := r.bind(`SELECT edit_event_id,editor,previous_content,new_content,` + r.timeProjection("edited_at") + ` FROM message_edits
 WHERE device_id=? AND chat_jid=? AND original_message_id=? ORDER BY edited_at,edit_event_id LIMIT ? OFFSET ?`)
	rows, err := r.db.QueryContext(ctx, query.text, device, q.ChatJID, q.MessageID, q.Limit, q.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chat.StoredEdit{}
	for rows.Next() {
		var e chat.StoredEdit
		if err := rows.Scan(&e.EventID, &e.Editor, &e.Before, &e.After, scanTime(&e.EditedAt)); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
