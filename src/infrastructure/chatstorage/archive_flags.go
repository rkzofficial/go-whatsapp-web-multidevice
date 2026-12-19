package chatstorage

import (
	"context"
	"errors"
	"time"

	"github.com/sirupsen/logrus"
)

const archiveFlagMigration = `
 ALTER TABLE messages ADD COLUMN starred BOOLEAN;
 ALTER TABLE messages ADD COLUMN forwarded BOOLEAN;
 ALTER TABLE messages ADD COLUMN star_changed_ms BIGINT;
 CREATE INDEX idx_messages_starred ON messages(device_id,timestamp,id) WHERE starred=TRUE;
 CREATE INDEX idx_messages_forwarded ON messages(device_id,timestamp,id) WHERE forwarded=TRUE;`

// Timestamp ordering prevents delayed linked-device events from undoing a newer change.
// Never synthesize a message for a star received before its chat is synchronized.
func (r *SQLRepository) SetMessageStar(ctx context.Context, deviceID, chatJID, id string, starred bool, at time.Time) error {
	if deviceID == "" || chatJID == "" || id == "" {
		return errors.New("star requires device, chat and message IDs")
	}
	result, err := r.bind(`UPDATE messages SET starred=?,star_changed_ms=?
 WHERE device_id=? AND chat_jid=? AND id=? AND (star_changed_ms IS NULL OR star_changed_ms<=?)`).execContext(ctx, r.db, starred, at.UnixMilli(), deviceID, chatJID, id, at.UnixMilli())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil {
		logrus.WithField("matched", n > 0).Info("Message star update processed")
	}
	return err
}
