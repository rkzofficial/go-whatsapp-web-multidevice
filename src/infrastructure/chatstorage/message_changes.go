package chatstorage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
)

// SQLite serializes writers. PostgreSQL takes a transaction lock per account
// before assigning sequence numbers so a later commit cannot skip an earlier one.
// Avoid updating a shared counter row in repeatable-read chat cleanup. That would
// force a snapshot retry when a concurrent history batch committed.
const changeTables = `
CREATE TABLE muse_streams (
 device_id TEXT PRIMARY KEY, stream TEXT NOT NULL, seq BIGINT NOT NULL
);
CREATE TABLE muse_changes (
 device_id TEXT NOT NULL, seq BIGINT NOT NULL, operation TEXT NOT NULL,
 chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, message_time TEXT NOT NULL,
 recorded_ms BIGINT NOT NULL, PRIMARY KEY(device_id,seq)
);
`

const changedIdentity = `OLD.id<>NEW.id OR OLD.chat_jid<>NEW.chat_jid OR OLD.device_id<>NEW.device_id`
const sqliteChangeMigration = changeTables + `
CREATE TRIGGER muse_change_insert AFTER INSERT ON messages BEGIN
` + sqliteNewChange + `END;
CREATE TRIGGER muse_change_delete AFTER DELETE ON messages BEGIN
` + sqliteOldChange + `END;
CREATE TRIGGER muse_change_move AFTER UPDATE ON messages WHEN ` + changedIdentity + ` BEGIN
` + sqliteOldChange + sqliteNewChange + `END;
CREATE TRIGGER muse_change_update AFTER UPDATE ON messages WHEN NOT (` + changedIdentity + `) AND
 (OLD.content IS NOT NEW.content OR OLD.sender IS NOT NEW.sender OR OLD.timestamp IS NOT NEW.timestamp
 OR OLD.is_from_me IS NOT NEW.is_from_me OR OLD.media_type IS NOT NEW.media_type OR OLD.filename IS NOT NEW.filename
 OR OLD.starred IS NOT NEW.starred OR OLD.forwarded IS NOT NEW.forwarded OR OLD.context_metadata IS NOT NEW.context_metadata)
 BEGIN
` + sqliteNewChange + `END;`
const sqliteNewChange = `
 INSERT INTO muse_streams(device_id,stream,seq) VALUES(NEW.device_id,lower(hex(randomblob(16))),1)
 ON CONFLICT(device_id) DO UPDATE SET seq=seq+1;
 INSERT INTO muse_changes SELECT NEW.device_id,seq,'upsert',NEW.chat_jid,NEW.id,NEW.timestamp,
 CAST((julianday('now')-2440587.5)*86400000 AS INTEGER) FROM muse_streams WHERE device_id=NEW.device_id;
`
const sqliteOldChange = `
 INSERT INTO muse_streams(device_id,stream,seq) VALUES(OLD.device_id,lower(hex(randomblob(16))),1)
 ON CONFLICT(device_id) DO UPDATE SET seq=seq+1;
 INSERT INTO muse_changes SELECT OLD.device_id,seq,'delete',OLD.chat_jid,OLD.id,OLD.timestamp,
 CAST((julianday('now')-2440587.5)*86400000 AS INTEGER) FROM muse_streams WHERE device_id=OLD.device_id;
`

const postgresChangeMigration = changeTables + `
CREATE SEQUENCE muse_change_seq;
INSERT INTO muse_streams SELECT DISTINCT device_id, '', 0 FROM messages;
UPDATE muse_streams SET stream=gen_random_uuid()::text;
CREATE FUNCTION muse_track_message() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n bigint;
BEGIN
 IF TG_OP='UPDATE' AND NOT (` + changedIdentity + `) AND
 ROW(OLD.content,OLD.sender,OLD.timestamp,OLD.is_from_me,OLD.media_type,OLD.filename,OLD.starred,OLD.forwarded,OLD.context_metadata)
 IS NOT DISTINCT FROM
 ROW(NEW.content,NEW.sender,NEW.timestamp,NEW.is_from_me,NEW.media_type,NEW.filename,NEW.starred,NEW.forwarded,NEW.context_metadata)
 THEN RETURN NULL; END IF;
 IF TG_OP='DELETE' OR (TG_OP='UPDATE' AND (` + changedIdentity + `)) THEN
 PERFORM pg_advisory_xact_lock(hashtextextended(OLD.device_id, 749852));
 IF NOT EXISTS(SELECT FROM muse_streams WHERE device_id=OLD.device_id) THEN
 INSERT INTO muse_streams VALUES(OLD.device_id,gen_random_uuid()::text,0) ON CONFLICT DO NOTHING;
 END IF;
 n:=nextval('muse_change_seq');
 INSERT INTO muse_changes VALUES(OLD.device_id,n,'delete',OLD.chat_jid,OLD.id,OLD.timestamp,
 (extract(epoch from clock_timestamp())*1000)::bigint);
 END IF;
 IF TG_OP<>'DELETE' THEN
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.device_id, 749852));
 IF NOT EXISTS(SELECT FROM muse_streams WHERE device_id=NEW.device_id) THEN
 INSERT INTO muse_streams VALUES(NEW.device_id,gen_random_uuid()::text,0) ON CONFLICT DO NOTHING;
 END IF;
 n:=nextval('muse_change_seq');
 INSERT INTO muse_changes VALUES(NEW.device_id,n,'upsert',NEW.chat_jid,NEW.id,NEW.timestamp,
 (extract(epoch from clock_timestamp())*1000)::bigint);
 END IF;
 RETURN NULL;
END; $$;
CREATE TRIGGER muse_message_change AFTER INSERT OR UPDATE OR DELETE ON messages
 FOR EACH ROW EXECUTE FUNCTION muse_track_message();`

func (r *SQLRepository) MessageChanges(ctx context.Context, device, since string, limit int) (chat.ChangePage, error) {
	page := chat.ChangePage{Changes: []chat.MessageChange{}, Next: "beginning"}
	if device == "" || limit < 1 || limit > 100 {
		return page, errors.New("invalid change query")
	}
	var stream string
	var high int64
	err := r.bind("SELECT stream,COALESCE((SELECT MAX(c.seq) FROM muse_changes c WHERE c.device_id=s.device_id),0) FROM muse_streams s WHERE device_id=?").rowContext(ctx, r.db, device).Scan(&stream, &high)
	if errors.Is(err, sql.ErrNoRows) {
		if since != "" && since != "beginning" {
			return page, errors.New("checkpoint no longer available")
		}
		return page, nil
	}
	if err != nil {
		return page, err
	}
	cursor := func(n int64) string { return stream + ":" + strconv.FormatInt(n, 10) }
	if since == "" {
		page.Next = cursor(high)
		return page, nil
	}
	var seq int64
	if since != "beginning" {
		id, raw, _ := strings.Cut(since, ":")
		seq, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id != stream || seq < 0 || seq > high {
			return page, errors.New("checkpoint does not match this archive")
		}
	}
	page.Next = cursor(seq)
	if seq == high {
		return page, nil
	}
	rows, err := r.db.QueryContext(ctx, r.bind(`SELECT c.seq,c.operation,c.chat_jid,c.message_id,c.message_time,c.recorded_ms
 FROM muse_changes c JOIN muse_streams s ON s.device_id=c.device_id
 WHERE c.device_id=? AND s.stream=? AND c.seq>? AND c.seq<=? ORDER BY c.seq LIMIT ?`).text, device, stream, seq, high, limit)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item chat.MessageChange
		if err := rows.Scan(&item.Sequence, &item.Operation, &item.ChatJID, &item.MessageID, &item.MessageTime, &item.RecordedMS); err != nil {
			return page, err
		}
		// Keep the public operation compatible with existing checkpoint consumers.
		switch item.Operation {
		case "reaction", "poll_vote":
			item.ChangeKind, item.Operation = item.Operation, "upsert"
		case "delete":
			item.ChangeKind = "delete"
		default:
			item.ChangeKind = "message"
		}
		if !r.postgres && item.Sequence != seq+1 {
			return page, errors.New("change history interrupted")
		}
		if stamp, err := time.Parse(storageTimeLayout, item.MessageTime); err == nil {
			item.MessageTime = stamp.UTC().Format(time.RFC3339Nano)
		}
		seq = item.Sequence
		page.Changes = append(page.Changes, item)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Changes) == 0 {
		return page, errors.New("change history no longer available")
	}
	page.Next = cursor(seq)
	page.More = seq < high
	return page, nil
}

// commitRelatedChange publishes an upsert for an existing parent in the same
// transaction as its reaction or vote. Match the message triggers' lock order.
func (r *SQLRepository) commitRelatedChange(ctx context.Context, tx *sql.Tx, result sql.Result, device, jid, id, kind string) error {
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return tx.Commit()
	}
	var stamp string
	err = tx.QueryRowContext(ctx, r.bind("SELECT CAST(timestamp AS TEXT) FROM messages WHERE device_id=? AND chat_jid=? AND id=?").text, device, jid, id).Scan(&stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if r.postgres {
		if _, err = r.bind("SELECT pg_advisory_xact_lock(hashtextextended(?,749852))").execContext(ctx, tx, device); err != nil {
			return err
		}
		if _, err = r.bind("INSERT INTO muse_streams VALUES(?,gen_random_uuid()::text,0) ON CONFLICT DO NOTHING").execContext(ctx, tx, device); err != nil {
			return err
		}
		_, err = r.bind("INSERT INTO muse_changes VALUES(?,nextval('muse_change_seq'),?,?,?,?,?)").execContext(ctx, tx, device, kind, jid, id, stamp, time.Now().UnixMilli())
	} else {
		if _, err = r.bind("INSERT INTO muse_streams VALUES(?,lower(hex(randomblob(16))),1) ON CONFLICT(device_id) DO UPDATE SET seq=seq+1").execContext(ctx, tx, device); err != nil {
			return err
		}
		_, err = r.bind("INSERT INTO muse_changes SELECT device_id,seq,?,?,?,?,? FROM muse_streams WHERE device_id=?").execContext(ctx, tx, kind, jid, id, stamp, time.Now().UnixMilli(), device)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
