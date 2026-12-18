package chatstorage

import (
	"strings"
	"unicode/utf8"
)

// ConfigureSearch runs after schema initialization, before starting workers.
// This derived index is optional. Keep it independent of the chat schema
// version so enabling or disabling it never changes the messages table.
func (r *SQLRepository) ConfigureSearch(enable bool) error {
	if r.postgres {
		return nil
	}
	var present bool
	if err := r.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='muse_search_v1')").Scan(&present); err != nil {
		return err
	}
	if !enable && !present {
		return nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if enable {
		_, err = tx.Exec(`
    CREATE VIRTUAL TABLE IF NOT EXISTS muse_search_v1 USING fts5(
        content, content='messages', tokenize='trigram'
    );
    CREATE TRIGGER IF NOT EXISTS muse_search_insert AFTER INSERT ON messages BEGIN
        INSERT INTO muse_search_v1(rowid,content) VALUES (new.rowid,new.content);
    END;
    CREATE TRIGGER IF NOT EXISTS muse_search_delete AFTER DELETE ON messages BEGIN
        INSERT INTO muse_search_v1(muse_search_v1,rowid,content) VALUES ('delete',old.rowid,old.content);
    END;
    CREATE TRIGGER IF NOT EXISTS muse_search_update AFTER UPDATE OF content ON messages
    WHEN old.content IS NOT new.content BEGIN
        INSERT INTO muse_search_v1(muse_search_v1,rowid,content) VALUES ('delete',old.rowid,old.content);
        INSERT INTO muse_search_v1(rowid,content) VALUES (new.rowid,new.content);
    END;`)
		if err != nil {
			return err
		}
		// VACUUM can renumber implicit SQLite rowids. Verify the external-content
		// table at startup and repair it after offline maintenance.
		if present {
			_, err = tx.Exec("INSERT INTO muse_search_v1(muse_search_v1,rank) VALUES ('integrity-check',1)")
		}
		if !present || err != nil {
			_, err = tx.Exec("INSERT INTO muse_search_v1(muse_search_v1) VALUES ('rebuild')")
		}
	} else {
		_, err = tx.Exec(`
   DROP TRIGGER IF EXISTS muse_search_insert;
   DROP TRIGGER IF EXISTS muse_search_delete;
   DROP TRIGGER IF EXISTS muse_search_update;
   DROP TABLE IF EXISTS muse_search_v1;`)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	r.fts5 = enable
	return nil
}

// Only narrow the candidate set. The ordinary substring predicate remains
// authoritative for case folding and literal wildcard characters.
func trigramPhrase(text string) string {
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) < 3 {
		return ""
	}
	return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
}
