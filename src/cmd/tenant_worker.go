package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	device "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/device"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/rest/helpers"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/rest/middleware"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/spf13/cobra"
)

// Each guest runs the same binary with private storage, an inherited Unix
// listener and no public ports. Only the supervisor receives browser traffic.
const guestSlot = "main"

type workerSpec struct{ DB, Owner, Subject, Prefix, RegistryID, WorkspaceID string }
type tenantWorker struct {
	subject, prefix string
	client          *http.Client
	process         *os.Process
	pipe            io.WriteCloser
	done            chan struct{}
}
type workerPool struct {
	mu       sync.Mutex
	workers  map[string]*tenantWorker
	root, db string
	reg      *tenancy.Registry
	closed   bool
}

func (p *workerPool) get(a tenancy.Account) (*tenantWorker, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || a.Admin {
		return nil, tenancy.ErrDenied
	}
	current, err := p.reg.Active(a.Subject)
	if err != nil || current != a {
		return nil, tenancy.ErrDenied
	}
	if w := p.workers[a.ID]; w != nil {
		select {
		case <-w.done:
			delete(p.workers, a.ID)
		default:
			if w.subject == a.Subject {
				return w, nil
			}
			return nil, tenancy.ErrDenied
		}
	}
	dir := filepath.Join(p.root, a.ID)
	if filepath.Base(dir) != a.ID || strings.ContainsAny(a.ID, "./\\") {
		return nil, tenancy.ErrDenied
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, tenancy.ErrDenied
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "gw-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(tmp, "s")
	defer func() {
		if err != nil {
			os.Remove(socket)
			os.Remove(tmp)
		}
	}()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	l.SetUnlinkOnClose(false)
	defer l.Close()
	file, err := l.File()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	cmd := exec.Command(exe, "tenant-worker")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir}
	cmd.ExtraFiles = []*os.File{file}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	prefix := "gw." + rand.Text() + "."
	if err = cmd.Start(); err != nil {
		in.Close()
		return nil, err
	}
	w := &tenantWorker{subject: a.Subject, prefix: prefix, process: cmd.Process, pipe: in, done: make(chan struct{})}
	w.client = &http.Client{Timeout: 30 * time.Minute, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	}, DisableCompression: true, ResponseHeaderTimeout: 30 * time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	go func() {
		_ = cmd.Wait()
		w.client.CloseIdleConnections()
		in.Close()
		os.Remove(socket)
		os.Remove(tmp)
		close(w.done)
	}()
	if err = json.NewEncoder(in).Encode(workerSpec{DB: p.db, Owner: p.reg.Owner, Subject: a.Subject, Prefix: prefix, RegistryID: p.reg.Identity, WorkspaceID: a.ID}); err != nil {
		w.stop()
		return nil, err
	}
	p.workers[a.ID] = w
	return w, nil
}

func (w *tenantWorker) stop() {
	w.pipe.Close()
	select {
	case <-w.done:
	case <-time.After(8 * time.Second):
		w.process.Kill()
		<-w.done
	}
}
func (p *workerPool) stop(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if w := p.workers[id]; w != nil {
		w.stop()
		delete(p.workers, id)
	}
}
func (p *workerPool) close() {
	p.mu.Lock()
	p.closed = true
	workers := p.workers
	p.workers = nil
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Go(w.stop)
	}
	wg.Wait()
}
func (p *workerPool) transfer(c fiber.Ctx) error {
	key := c.Get("X-Transfer-Token")
	if !strings.HasPrefix(key, "gw.") {
		return c.Next()
	}
	p.mu.Lock()
	var selected *tenantWorker
	for _, w := range p.workers {
		if strings.HasPrefix(key, w.prefix) {
			selected = w
			break
		}
	}
	p.mu.Unlock()
	if selected == nil {
		return c.SendStatus(404)
	}
	if _, err := p.reg.Active(selected.subject); err != nil {
		return c.SendStatus(404)
	}
	return selected.forward(c, "/mcp/transfer", "")
}

// Only explicit headers go to the private process. Never forward browser
// cookies, credentials, routing hints or a user-provided grant.
func (w *tenantWorker) forward(c fiber.Ctx, path, scope string) error {
	req, err := http.NewRequestWithContext(c.Context(), c.Method(), "http://worker"+path, bytes.NewReader(c.BodyRaw()))
	if err != nil {
		return c.SendStatus(400)
	}
	for _, h := range []string{"Content-Type", "Accept", "Mcp-Protocol-Version", "Mcp-Session-Id", "X-Device-Id", "Idempotency-Key", "X-Transfer-Token", "Upload-Offset"} {
		if v := c.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if scope != "" {
		req.Header.Set("X-Internal-Grant", scope)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return c.SendStatus(503)
	}
	streaming := false
	defer func() {
		if !streaming {
			resp.Body.Close()
		}
	}()
	for _, h := range []string{"Content-Type", "Mcp-Session-Id", "Upload-Offset", "Upload-Complete", "Content-Disposition", "Content-Length"} {
		if v := resp.Header.Get(h); v != "" {
			c.Set(h, v)
		}
	}
	c.Set("Cache-Control", "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Status(resp.StatusCode)
	if c.Method() == http.MethodHead {
		return nil
	}
	if path == "/mcp/transfer" && c.Method() == http.MethodGet && resp.StatusCode == 200 {
		// Fiber closes the response stream at the end of the download.
		streaming = true
		return c.SendStream(resp.Body, int(resp.ContentLength))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.SendStatus(502)
	}
	return c.Send(data)
}

func init() {
	rootCmd.AddCommand(&cobra.Command{Use: "tenant-worker", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return runTenantWorker() }})
}
func runTenantWorker() error {
	f := os.NewFile(3, "private")
	if f == nil {
		return errors.New("private listener required")
	}
	listener, err := net.FileListener(f)
	f.Close()
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, ok := listener.(*net.UnixListener); !ok {
		return tenancy.ErrDenied
	}
	var spec workerSpec
	if err = json.NewDecoder(os.Stdin).Decode(&spec); err != nil {
		return err
	}
	registry, err := tenancy.Open(spec.DB, spec.Owner, false)
	if err != nil {
		return err
	}
	defer registry.Close()
	a, err := registry.Active(spec.Subject)
	if err != nil || a.Admin || a.ID != spec.WorkspaceID || registry.Identity != spec.RegistryID {
		return tenancy.ErrDenied
	}
	// Parent exit or credential rotation closes stdin. Stop outbound work
	// even if an HTTP request is still pending.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { io.Copy(io.Discard, os.Stdin); cancel(); time.Sleep(8 * time.Second); os.Exit(1) }()
	config.AppStaticsRequireAuth = true
	config.AppUIEnabled = false
	config.AppUIAutoUpdate = false
	config.ChatwootEnabled = false
	config.WhatsappWebhook = nil
	config.WhatsappAutoDownloadMedia = false
	svc := initWorkspace(ctx, func(db *sql.DB, dm *whatsapp.DeviceManager) (func(string) bool, error) {
		bind := func(slot, jid string) bool {
			return ctx.Err() == nil && slot == guestSlot && registry.Bind(spec.Subject, slot, jid) == nil
		}
		dm.SetPairingPolicy(bind)
		for _, d := range dm.ListDevices() {
			if d.ID() != guestSlot || (d.JID() != "" && !bind(guestSlot, d.JID())) {
				return nil, tenancy.ErrDenied
			}
		}
		if _, ok := dm.GetDevice(guestSlot); !ok {
			if _, err := dm.CreateDevice(ctx, device.AddRequest{DeviceID: guestSlot}); err != nil {
				return nil, err
			}
		}
		if err := prepareGeneration(db, spec.Subject); err != nil {
			return nil, err
		}
		return func(slot string) bool {
			d, ok := dm.GetDevice(slot)
			return ok && d.JID() != "" && bind(slot, d.JID())
		}, nil
	})
	app := fiber.New(restFiberConfig())
	app.Use(middleware.Recovery(), middleware.IdempotencyKey())
	app.Use(func(c fiber.Ctx) error {
		if _, err := registry.Active(spec.Subject); err != nil {
			return c.SendStatus(403)
		}
		return c.Next()
	})
	svc.Deps.Transfers = mcp.RegisterTransfers(app, "/mcp/transfer")
	svc.Deps.Transfers.TicketPrefix = spec.Prefix
	app.Use("/mcp", func(c fiber.Ctx) error {
		g := oauth.ParseScope(c.Get("X-Internal-Grant"))
		if len(g.Scopes) == 0 || len(g.Devices) != 1 || g.Devices[0] != guestSlot {
			return c.SendStatus(403)
		}
		oauth.SetWorkerGrant(c, spec.Subject, g)
		return c.Next()
	})
	mcp.Register(app, svc.dm, svc.Deps)
	app.Get("/status", func(c fiber.Ctx) error {
		status, err := svc.App.Status(c.Context(), guestSlot)
		if err != nil {
			return c.SendStatus(503)
		}
		return c.JSON(fiber.Map{"connected": status.IsConnected, "linked": status.IsLoggedIn})
	})
	app.Post("/pair", func(c fiber.Ctx) error {
		qr, err := svc.App.Login(c.Context(), guestSlot)
		if err != nil {
			return c.SendStatus(409)
		}
		b, err := os.ReadFile(qr.ImagePath)
		if err != nil {
			return c.SendStatus(500)
		}
		c.Set("Content-Type", "image/png")
		return c.Send(b)
	})
	app.Post("/code", func(c fiber.Ctx) error {
		code, err := svc.App.LoginWithCode(c.Context(), guestSlot, c.FormValue("phone"))
		if err != nil {
			return c.SendStatus(409)
		}
		return c.JSON(fiber.Map{"code": code})
	})
	app.Post("/reconnect", func(c fiber.Ctx) error {
		if svc.App.Reconnect(c.Context(), guestSlot) != nil {
			return c.SendStatus(409)
		}
		return c.SendStatus(204)
	})
	app.Post("/logout", func(c fiber.Ctx) error {
		if svc.App.Logout(c.Context(), guestSlot) != nil {
			return c.SendStatus(409)
		}
		return c.SendStatus(204)
	})
	go websocket.RunHub()
	var workers sync.WaitGroup
	workers.Go(func() { helpers.SetAutoConnectAfterBooting(ctx, svc.App) })
	stopped := make(chan error, 1)
	go func() { stopped <- app.Listener(listener) }()
	select {
	case err = <-stopped:
		return err
	case <-ctx.Done():
	}
	shutdown, stop := context.WithTimeout(context.Background(), 6*time.Second)
	defer stop()
	if err = svc.shutdown(shutdown, app.ShutdownWithContext, &workers); err != nil {
		return err
	}
	return svc.db.Close()
}

// Only guest databases use this fence. Never resume an old generation's
// paused jobs or retries after credentials or grants have been rotated.
func prepareGeneration(db *sql.DB, subject string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("CREATE TABLE IF NOT EXISTS workspace_generation (subject TEXT PRIMARY KEY)"); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE scheduled_sends SET status='cancelled',lease_token='',lease_until=NULL
 WHERE status IN ('active','running','paused','failed') AND NOT EXISTS (SELECT 1 FROM workspace_generation WHERE subject=?)`, subject); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM workspace_generation"); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO workspace_generation VALUES (?)", subject); err != nil {
		return err
	}
	return tx.Commit()
}
