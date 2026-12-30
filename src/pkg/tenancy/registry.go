package tenancy

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/sqlite"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// The operator keeps the pre-existing OAuth subject. Guest subjects are random
// per credential generation. Rotation invalidates pending OAuth flows as well
// as grants without moving the underlying workspace.
type Account struct {
	ID, Login, Subject, State string
	Admin                     bool
}
type Registry struct {
	db       *sql.DB
	Owner    string
	Identity string
}

const schema = `
CREATE TABLE IF NOT EXISTS tenant_identity (singleton INTEGER PRIMARY KEY CHECK(singleton=1), identity_key TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tenant_accounts (
 id TEXT PRIMARY KEY, login TEXT NOT NULL UNIQUE, subject TEXT NOT NULL UNIQUE,
 state TEXT NOT NULL CHECK(state IN ('active','pending','disabled')),
 admin BOOLEAN NOT NULL, password_hash TEXT NOT NULL DEFAULT '',
 invitation TEXT UNIQUE, expires BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tenant_bindings (
 account TEXT PRIMARY KEY, tenant_id TEXT NOT NULL REFERENCES tenant_accounts(id),
 slot TEXT NOT NULL, UNIQUE(tenant_id,slot)
);
CREATE TABLE IF NOT EXISTS tenant_sessions (
 digest TEXT PRIMARY KEY, subject TEXT NOT NULL, expires BIGINT NOT NULL
);`

var loginPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
var ErrDenied = errors.New("invalid or unavailable account")

const columns = "id,login,subject,state,admin"

func Open(uri, owner string, initialize bool) (*Registry, error) {
	if uri == "" || !loginPattern.MatchString(owner) {
		return nil, ErrDenied
	}
	driver := sqlite.DriverName
	if strings.HasPrefix(uri, "postgres://") || strings.HasPrefix(uri, "postgresql://") {
		driver = "postgres"
	} else {
		uri = sqlite.FormatChatStorageURI(uri, true, true)
	}
	db, err := sql.Open(driver, uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	r := &Registry{db: db, Owner: owner}
	if initialize {
		if _, err = db.Exec(schema); err == nil {
			_, err = db.Exec("INSERT INTO tenant_identity(singleton,identity_key) VALUES(1,$1) ON CONFLICT DO NOTHING", rand.Text())
		}
		if err == nil {
			_, err = db.Exec("INSERT INTO tenant_accounts(id,login,subject,state,admin) VALUES ('owner',$1,$1,'active',TRUE) ON CONFLICT(id) DO NOTHING", owner)
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if db.QueryRow("SELECT identity_key FROM tenant_identity WHERE singleton=1").Scan(&r.Identity) != nil || !valid(r.Identity) {
		db.Close()
		return nil, ErrDenied
	}
	a, err := r.Active(owner)
	if err != nil || !a.Admin || a.ID != "owner" || a.Login != owner {
		db.Close()
		return nil, ErrDenied
	}
	return r, nil
}

func (r *Registry) Close() error { return r.db.Close() }
func (r *Registry) Active(subject string) (a Account, err error) {
	err = r.db.QueryRow("SELECT "+columns+" FROM tenant_accounts WHERE subject=$1 AND state='active'", subject).Scan(&a.ID, &a.Login, &a.Subject, &a.State, &a.Admin)
	if err != nil {
		return Account{}, ErrDenied
	}
	return a, nil
}
func (r *Registry) List() ([]Account, error) {
	rows, err := r.db.Query("SELECT " + columns + " FROM tenant_accounts ORDER BY login")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		if err = rows.Scan(&a.ID, &a.Login, &a.Subject, &a.State, &a.Admin); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return ErrDenied
	}
	return nil
}

// Manage is called only by the authenticated operator. Existing logins and
// workspace IDs are never reused. A reset requires a fresh invitation.
func (r *Registry) Manage(action, login string) (string, error) {
	if !loginPattern.MatchString(login) || strings.EqualFold(login, r.Owner) {
		return "", ErrDenied
	}
	code := rand.Text() + rand.Text()
	until := time.Now().Add(30 * time.Minute).Unix()
	next := "guest-" + rand.Text()
	var err error
	switch action {
	case "invite":
		err = changed(r.db.Exec("INSERT INTO tenant_accounts(id,login,subject,state,admin,invitation,expires) VALUES ($1,$2,$3,'pending',FALSE,$4,$5)", rand.Text(), login, next, digest(code), until))
	case "reset":
		err = changed(r.db.Exec("UPDATE tenant_accounts SET subject=$1,state='pending',password_hash='',invitation=$2,expires=$3 WHERE login=$4 AND admin=FALSE", next, digest(code), until, login))
	case "disable":
		return "", changed(r.db.Exec("UPDATE tenant_accounts SET subject=$1,state='disabled',password_hash='',invitation=NULL,expires=0 WHERE login=$2 AND admin=FALSE", next, login))
	case "revoke":
		return "", changed(r.db.Exec("UPDATE tenant_accounts SET subject=$1 WHERE login=$2 AND admin=FALSE AND state='active'", next, login))
	default:
		return "", ErrDenied
	}
	if err != nil {
		return "", ErrDenied
	}
	return code, nil
}
func (r *Registry) Enroll(login, code, password string) error {
	if len(password) < 12 || len(password) > 72 || len(code) < 32 {
		return ErrDenied
	}
	var ok int
	if err := r.db.QueryRow("SELECT 1 FROM tenant_accounts WHERE login=$1 AND invitation=$2 AND expires>$3 AND state='pending'", login, digest(code), time.Now().Unix()).Scan(&ok); err != nil {
		return ErrDenied
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return ErrDenied
	}
	return changed(r.db.Exec("UPDATE tenant_accounts SET state='active',password_hash=$1,invitation=NULL,expires=0 WHERE login=$2 AND invitation=$3 AND expires>$4 AND state='pending' AND admin=FALSE", string(hash), login, digest(code), time.Now().Unix()))
}
func (r *Registry) Login(login, password string, ownerAuth func(string, string) bool) (string, bool) {
	if login == r.Owner && ownerAuth != nil && ownerAuth(login, password) {
		_, err := r.Active(login)
		return login, err == nil
	}
	var subject, hash string
	if len(password) > 72 || r.db.QueryRow("SELECT subject,password_hash FROM tenant_accounts WHERE login=$1 AND state='active' AND admin=FALSE", login).Scan(&subject, &hash) != nil {
		return "", false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", false
	}
	_, err := r.Active(subject)
	return subject, err == nil
}

const SessionTTL = 4 * time.Hour

func (r *Registry) Session(subject string) (string, error) {
	if _, err := r.Active(subject); err != nil {
		return "", err
	}
	token := rand.Text() + rand.Text()
	_, err := r.db.Exec("DELETE FROM tenant_sessions WHERE expires<=$1", time.Now().Unix())
	if err != nil {
		return "", err
	}
	_, err = r.db.Exec("INSERT INTO tenant_sessions(digest,subject,expires) VALUES($1,$2,$3)", digest(token), subject, time.Now().Add(SessionTTL).Unix())
	return token, err
}
func (r *Registry) Resolve(token string) (Account, error) {
	var sub string
	if token == "" || r.db.QueryRow("SELECT subject FROM tenant_sessions WHERE digest=$1 AND expires>$2", digest(token), time.Now().Unix()).Scan(&sub) != nil {
		return Account{}, ErrDenied
	}
	return r.Active(sub)
}
func (r *Registry) SignOut(token string) error {
	_, err := r.db.Exec("DELETE FROM tenant_sessions WHERE digest=$1", digest(token))
	return err
}

// Bind pins the first paired account to its tenant and slot. A new phone
// needs a new workspace. The unique constraints arbitrate concurrent claims.
func (r *Registry) Bind(subject, slot, canonical string) error {
	if !valid(canonical) || !valid(slot) {
		return ErrDenied
	}
	a, err := r.Active(subject)
	if err != nil {
		return err
	}
	key := digest(canonical)
	_, err = r.db.Exec("INSERT INTO tenant_bindings(account,tenant_id,slot) SELECT $1,id,$2 FROM tenant_accounts WHERE subject=$3 AND state='active' ON CONFLICT DO NOTHING", key, slot, subject)
	if err != nil {
		return err
	}
	var n int
	if r.db.QueryRow("SELECT 1 FROM tenant_bindings WHERE account=$1 AND tenant_id=$2 AND slot=$3", key, a.ID, slot).Scan(&n) != nil {
		return ErrDenied
	}
	return nil
}
