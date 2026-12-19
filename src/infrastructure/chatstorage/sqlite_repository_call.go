package chatstorage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	domainChatStorage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
)

// GetCallRecords retrieves stored call records (synthetic messages with
// media_type "call") newest first, together with the unpaginated total.
func (r *SQLRepository) GetCallRecords(filter *domainChatStorage.CallRecordFilter) ([]*domainChatStorage.Message, int64, error) {
	if filter == nil || filter.DeviceID == "" {
		return nil, 0, fmt.Errorf("device_id is required for call record queries (data isolation)")
	}

	const callScope = " AND media_type = 'call'"
	const countDeviceCalls = "SELECT COUNT(*) FROM messages WHERE device_id = ?" + callScope
	selectDeviceCalls := "SELECT " + r.messageProjection() + " FROM messages WHERE device_id = ?" + callScope
	var countQuery sqlTemplate = countDeviceCalls
	query := selectDeviceCalls
	args := []any{filter.DeviceID}
	if len(filter.ChatJIDs) > 0 {
		// Bind the alias list as one parameter, keeping the indexed chat_jid predicate.
		jids, err := json.Marshal(filter.ChatJIDs)
		if err != nil {
			return nil, 0, err
		}
		chatFilter := " AND chat_jid IN (" + r.jsonArrayValues() + ")"
		countQuery += chatFilter
		query += chatFilter
		args = append(args, string(jids))
	}

	// A call may arrive while counting. Return a page from the same snapshot.
	tx, err := r.readSnapshot(context.Background())
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int64
	if err := r.bind(countQuery).row(tx, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	query += " ORDER BY timestamp DESC, id DESC, chat_jid ASC"
	if filter.Limit > 0 {
		filter.Limit = min(filter.Limit, 1000)
		query += " LIMIT ? OFFSET ?"
		args = append(args, filter.Limit, max(filter.Offset, 0))
	}

	rows, err := r.bind(query).query(tx, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var messages []*domainChatStorage.Message
	for rows.Next() {
		message, err := r.scanMessage(rows)
		if err != nil {
			return nil, 0, err
		}
		messages = append(messages, message)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return messages, total, nil
}

// InsertCallOffer cannot overwrite a result that arrived before a replayed offer.
func (r *SQLRepository) InsertCallOffer(ctx context.Context, m *domainChatStorage.Message) error {
	if m.DeviceID == "" || m.ChatJID == "" || m.ID == "" || m.MediaType != "call" || m.IsFromMe {
		return fmt.Errorf("invalid incoming call")
	}
	_, err := r.bind(messageInsert+messageValues+` ON CONFLICT(id,chat_jid,device_id) DO NOTHING`).execContext(ctx, r.db, messageArgs(m, time.Now())...)
	return err
}

// UpdateCallState cannot resurrect a deleted offer, clobber a racing sync or
// update an unrelated sender. The content change also wakes the change feed.
func (r *SQLRepository) UpdateCallState(ctx context.Context, m *domainChatStorage.Message, content, metadata string) (bool, error) {
	if m.DeviceID == "" || m.ChatJID == "" || m.ID == "" || m.Sender == "" {
		return false, fmt.Errorf("incomplete incoming call scope")
	}
	result, err := r.bind(`UPDATE messages SET content=?,call_metadata=?,updated_at=?
       WHERE device_id=? AND chat_jid=? AND id=? AND sender=? AND media_type='call'
       AND NOT is_from_me AND call_metadata=?`).execContext(ctx, r.db, content, metadata, time.Now(), m.DeviceID, m.ChatJID, m.ID, m.Sender, m.CallMetadata)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
