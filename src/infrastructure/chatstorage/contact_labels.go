package chatstorage

import (
	"context"
	"errors"
	"strings"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
)

const contactLabelMigration = `
 CREATE TABLE muse_contact_labels(
 device_id TEXT NOT NULL,
 jid TEXT NOT NULL,
 label_key TEXT NOT NULL,
 label_value TEXT NOT NULL,
 PRIMARY KEY(device_id,jid,label_key)
 );`

func (r *SQLRepository) ChangeContactLabel(ctx context.Context, device string, req chat.LabelRequest) error {
	if device == "" || req.JID == "" {
		return errors.New("contact label requires account and contact")
	}
	key := "alias"
	if req.Kind == "tag" {
		key = "tag:" + strings.ToLower(req.Value)
	} else if req.Kind != "alias" {
		return errors.New("unknown contact label kind")
	}
	if req.Remove {
		_, err := r.bind("DELETE FROM muse_contact_labels WHERE device_id=? AND jid=? AND label_key=?").execContext(ctx, r.db, device, req.JID, key)
		return err
	}
	_, err := r.bind(`INSERT INTO muse_contact_labels (device_id,jid,label_key,label_value) VALUES (?,?,?,?)
 ON CONFLICT(device_id,jid,label_key) DO UPDATE SET label_value=excluded.label_value`).execContext(ctx, r.db, device, req.JID, key, req.Value)
	return err
}

func (r *SQLRepository) ContactLabels(device, jid string) ([]chat.ContactLabel, error) {
	if device == "" {
		return nil, errors.New("contact labels require account")
	}
	query := sqlTemplate("SELECT jid,label_key,label_value FROM muse_contact_labels WHERE device_id=?")
	args := []any{device}
	if jid != "" {
		query += " AND jid=?"
		args = append(args, jid)
	}
	rows, err := r.bind(query+" ORDER BY jid,label_key").query(r.db, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chat.ContactLabel
	for rows.Next() {
		var label chat.ContactLabel
		var key string
		if err = rows.Scan(&label.JID, &key, &label.Value); err != nil {
			return nil, err
		}
		label.Kind = "alias"
		if strings.HasPrefix(key, "tag:") {
			label.Kind = "tag"
		}
		out = append(out, label)
	}
	return out, rows.Err()
}
