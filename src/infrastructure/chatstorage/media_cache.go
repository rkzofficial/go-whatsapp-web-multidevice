package chatstorage

import (
	"context"
	"database/sql"
	"errors"
)

const mediaCacheMigration = `
ALTER TABLE messages ADD COLUMN cached_path TEXT;
ALTER TABLE messages ADD COLUMN cached_mime TEXT;`

func (r *SQLRepository) CachedMedia(ctx context.Context, device, jid, id string) (string, string, error) {
	if device == "" || jid == "" || id == "" {
		return "", "", errors.New("missing cache scope")
	}
	var path, mime string
	err := r.bind("SELECT cached_path,COALESCE(cached_mime,'') FROM messages WHERE device_id=? AND chat_jid=? AND id=? AND cached_path IS NOT NULL").rowContext(ctx, r.db, device, jid, id).Scan(&path, &mime)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	return path, mime, err
}
func (r *SQLRepository) RememberMedia(ctx context.Context, device, jid, id, path, mime string) error {
	if device == "" || jid == "" || id == "" || path == "" {
		return errors.New("missing cache identity")
	}
	_, err := r.bind("UPDATE messages SET cached_path=?,cached_mime=? WHERE device_id=? AND chat_jid=? AND id=?").execContext(ctx, r.db, path, mime, device, jid, id)
	return err
}
