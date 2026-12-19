package chatstorage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
)

const voteMigration = `
CREATE TABLE muse_votes(
 device_id TEXT NOT NULL,chat_jid TEXT NOT NULL,poll_message_id TEXT NOT NULL,
 voter TEXT NOT NULL,stamp BIGINT NOT NULL,hashes TEXT NOT NULL,
 PRIMARY KEY(device_id,chat_jid,poll_message_id,voter),
 FOREIGN KEY(device_id,chat_jid,poll_message_id) REFERENCES poll_definitions(device_id,chat_jid,poll_message_id) ON DELETE CASCADE
);`

// SQLite foreign keys are a per-connection setting.
const sqliteVoteMigration = voteMigration + `
CREATE TRIGGER muse_votes_cleanup AFTER DELETE ON poll_definitions BEGIN
 DELETE FROM muse_votes WHERE device_id=OLD.device_id AND chat_jid=OLD.chat_jid AND poll_message_id=OLD.poll_message_id;
END;`

// Keep empty selections as withdrawals. Only record votes for a known poll
// in this account and chat, never an ID-only match from another conversation.
func (r *SQLRepository) ObserveVote(ctx context.Context, device, jid, id, voter string, stamp int64, hashes []string) error {
	if device == "" || jid == "" || id == "" || voter == "" || stamp <= 0 {
		return errors.New("invalid poll vote scope or time")
	}
	if hashes == nil {
		hashes = []string{}
	}
	raw, err := json.Marshal(hashes)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := r.bind(`INSERT INTO muse_votes(device_id,chat_jid,poll_message_id,voter,stamp,hashes)
 SELECT device_id,chat_jid,poll_message_id,?,?,? FROM poll_definitions
 WHERE device_id=? AND chat_jid=? AND poll_message_id=?
 ON CONFLICT(device_id,chat_jid,poll_message_id,voter) DO UPDATE SET stamp=excluded.stamp,hashes=excluded.hashes
 WHERE excluded.stamp>muse_votes.stamp OR (excluded.stamp=muse_votes.stamp AND excluded.hashes='[]' AND muse_votes.hashes<>'[]')`).execContext(ctx, tx, voter, stamp, string(raw), device, jid, id)
	if err != nil {
		return err
	}
	return r.commitRelatedChange(ctx, tx, result, device, jid, id, "poll_vote")
}
func (r *SQLRepository) pollResults(ctx context.Context, device string, q chat.ArchiveQuery, options []storage.PollOption) (*chat.PollResults, error) {
	rows, err := r.db.QueryContext(ctx, r.bind(`SELECT voter,hashes FROM muse_votes WHERE device_id=? AND chat_jid=? AND poll_message_id=? AND hashes<>'[]' ORDER BY voter`).text, device, q.ChatJID, q.MessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &chat.PollResults{Coverage: "observed_partial", Counts: map[string]int{}, Voters: []chat.PollVoter{}}
	names := map[string]string{}
	for _, opt := range options {
		names[strings.ToLower(opt.Hash)] = opt.Name
		result.Counts[opt.Name] = 0
	}
	for rows.Next() {
		v := chat.PollVoter{Options: []string{}}
		var raw string
		if err := rows.Scan(&v.JID, &raw); err != nil {
			return nil, err
		}
		var hashes []string
		if err := json.Unmarshal([]byte(raw), &hashes); err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, hash := range hashes {
			hash = strings.ToLower(hash)
			if seen[hash] {
				continue
			}
			seen[hash] = true
			if name, ok := names[hash]; ok {
				v.Options = append(v.Options, name)
				result.Counts[name]++
			} else {
				v.Unknown = append(v.Unknown, hash)
			}
		}
		result.Voters = append(result.Voters, v)
	}
	return result, rows.Err()
}
