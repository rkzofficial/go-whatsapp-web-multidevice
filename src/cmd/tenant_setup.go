package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/sqlite"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/gofiber/fiber/v3"
	"github.com/spf13/cobra"
	"golang.org/x/time/rate"
)

type tenantPortal struct {
	registry *tenancy.Registry
	pool     *workerPool
	origin   string
	auth     basicAuthAccounts
	slots    []string
	attempts *rate.Limiter
}

func tenantSettings() (root, uri, owner string, slots []string, err error) {
	root, err = filepath.Abs(filepath.Join(config.PathStorages, "workspaces"))
	if err != nil {
		return
	}
	owner = os.Getenv("GOWA_SHARED_OWNER")
	uri = os.Getenv("GOWA_SHARED_DATABASE")
	if uri == "" {
		uri = (&url.URL{Scheme: "file", Path: filepath.Join(root, "accounts.db")}).String()
	} else if !whatsapp.IsPostgresURI(uri) {
		err = errors.New("expected PostgreSQL registry or the default private SQLite store")
		return
	}
	slots = splitComma(os.Getenv("GOWA_SHARED_SLOTS"))
	slices.Sort(slots)
	if owner == "" || len(slots) == 0 || len(slices.Compact(slices.Clone(slots))) != len(slots) {
		err = errors.New("set GOWA_SHARED_OWNER and the exact GOWA_SHARED_SLOTS inventory")
	}
	return
}
func verifyOwner(accounts basicAuthAccounts, owner string, slots, actual []string) error {
	slices.Sort(actual)
	if len(accounts) != 1 || accounts[owner] == "" || !slices.Equal(slots, actual) {
		return errors.New("single owner or slot inventory mismatch")
	}
	if config.AppBasePath != "" || config.AppDebug || !config.AppStaticsRequireAuth || !config.McpEnabled || !config.McpOAuthEnabled || config.AppAllowUnauthenticated || config.ChatwootEnabled {
		return errors.New("sharing requires root path, protected statics, authenticated MCP OAuth, debug and Chatwoot disabled")
	}
	u, err := url.Parse(config.McpOAuthIssuerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.Trim(u.Path, "/") != "" || (config.McpOAuthResourceURL != "" && config.McpOAuthResourceURL != "https://"+u.Host+"/mcp") {
		return errors.New("sharing requires a root HTTPS issuer and /mcp resource")
	}
	return nil
}

// Preview reads only registered slot names and canonical account addresses.
// It never loads a WhatsApp client, starts queues or writes to the owner store.
func init() {
	var apply bool
	c := &cobra.Command{Use: "tenant-init", Short: "Check owner adoption and optionally initialize a separate tenant registry", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		initEnvConfig()
		loadMcpOAuthEnvConfig()
		loadHTTPHardeningConfig()
		root, uri, owner, slots, err := tenantSettings()
		if err != nil {
			return err
		}
		accounts, err := parseBasicAuthAccounts(config.AppBasicAuthCredential)
		if err != nil {
			return err
		}
		raw, err := chatStorageURI()
		if err != nil {
			return err
		}
		driver := "postgres"
		if !whatsapp.IsPostgresURI(raw) {
			driver = sqlite.DriverName
			u, e := url.Parse(raw)
			if e != nil {
				return e
			}
			q := u.Query()
			q.Set("mode", "ro")
			u.RawQuery = q.Encode()
			raw = u.String()
		}
		db, err := sql.Open(driver, raw)
		if err != nil {
			return errors.New("cannot open owner registry")
		}
		defer db.Close()
		rows, err := db.QueryContext(cmd.Context(), "SELECT device_id,COALESCE(jid,'') FROM devices")
		if err != nil {
			return errors.New("cannot read owner slot metadata")
		}
		defer rows.Close()
		var actual []string
		bound := map[string]string{}
		for rows.Next() {
			var id, jid string
			if err = rows.Scan(&id, &jid); err != nil {
				return err
			}
			actual = append(actual, id)
			if jid != "" {
				bound[id] = jid
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if err = verifyOwner(accounts, owner, slots, actual); err != nil {
			return err
		}
		fmt.Printf("Validated %d owner slots, %d paired. No session or OAuth data moved.\n", len(actual), len(bound))
		if !apply {
			return nil
		}
		if err = os.MkdirAll(root, 0700); err != nil {
			return err
		}
		marker := filepath.Join(root, "enabled")
		if _, e := os.Stat(marker); !os.IsNotExist(e) {
			return errors.New("shared registry already initialized or inaccessible")
		}
		reg, err := tenancy.Open(uri, owner, true)
		if err != nil {
			return errors.New("tenant registry initialization failed")
		}
		defer reg.Close()
		for slot, jid := range bound {
			if err = reg.Bind(owner, slot, jid); err != nil {
				return err
			}
		}
		out, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = out.WriteString(reg.Identity + "\n" + strings.Join(slots, ","))
		return errors.Join(err, out.Close())
	}}
	c.Flags().BoolVar(&apply, "apply", false, "initialize the separate registry after checking exact ownership")
	rootCmd.AddCommand(c)
}

func openPortal(dm *whatsapp.DeviceManager, accounts basicAuthAccounts) (*tenantPortal, error) {
	root, uri, owner, slots, err := tenantSettings()
	if root == "" {
		return nil, err
	}
	policy, marker := os.ReadFile(filepath.Join(root, "enabled"))
	_, rootErr := os.Stat(root)
	if owner == "" && os.IsNotExist(rootErr) && os.IsNotExist(marker) && os.Getenv("GOWA_SHARED_SLOTS") == "" && os.Getenv("GOWA_SHARED_DATABASE") == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if marker != nil || dm == nil {
		return nil, errors.New("sharing was not initialized")
	}
	if err = verifyOwner(accounts, owner, slots, deviceIDs(dm)()); err != nil {
		return nil, err
	}
	reg, err := tenancy.Open(uri, owner, false)
	if err != nil {
		return nil, errors.New("shared registry unavailable")
	}
	if string(policy) != reg.Identity+"\n"+strings.Join(slots, ",") {
		reg.Close()
		return nil, errors.New("shared registry or slot inventory changed")
	}
	for _, inst := range dm.ListDevices() {
		if jid := inst.JID(); jid != "" && reg.Bind(owner, inst.ID(), jid) != nil {
			reg.Close()
			return nil, tenancy.ErrDenied
		}
	}
	dm.SetPairingPolicy(func(slot, jid string) bool { return slices.Contains(slots, slot) && reg.Bind(owner, slot, jid) == nil })
	pool := &workerPool{reg: reg, db: uri, root: root, workers: make(map[string]*tenantWorker)}
	p := &tenantPortal{registry: reg, pool: pool, origin: strings.TrimRight(config.McpOAuthIssuerURL, "/"), slots: slots, auth: accounts, attempts: rate.NewLimiter(rate.Every(time.Second), 12)}
	return p, nil
}
func (p *tenantPortal) Authenticate(login, password string) (string, bool) {
	if !p.attempts.Allow() {
		return "", false
	}
	return p.registry.Login(login, password, p.auth.validate)
}
func (p *tenantPortal) ActiveSubject(subject string) bool {
	_, err := p.registry.Active(subject)
	return err == nil
}
func (p *tenantPortal) Slots(subject string) []string {
	a, err := p.registry.Active(subject)
	if err != nil {
		return nil
	}
	if a.Admin {
		return slices.Clone(p.slots)
	}
	return []string{guestSlot}
}
func (p *tenantPortal) route(c fiber.Ctx) error {
	subject := oauth.MCPSubject(c.RequestCtx())
	a, err := p.registry.Active(subject)
	if err != nil {
		return c.SendStatus(401)
	}
	if a.Admin {
		return c.Next()
	}
	grant, ok := oauth.MCPGrant(c.RequestCtx())
	if !ok || len(grant.Devices) != 1 || grant.Devices[0] != guestSlot || c.Path() != "/mcp" {
		return c.SendStatus(403)
	}
	w, err := p.pool.get(a)
	if err != nil {
		return c.SendStatus(503)
	}
	return w.forward(c, "/mcp", grant.String())
}
func (p *tenantPortal) supervise(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		list, err := p.registry.List()
		if err == nil {
			for _, a := range list {
				if !a.Admin && a.State == "active" {
					_, _ = p.pool.get(a)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
