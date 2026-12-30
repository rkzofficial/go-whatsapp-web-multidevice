package cmd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
	hub "github.com/aldinokemal/go-whatsapp-web-multidevice/ui/websocket"
	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
)

//go:embed tenant_portal.html
var portalHTML string

const sessionName = "__Host-gowa-session"
const csrfName = "__Host-gowa-csrf"

func portalCookie(c fiber.Ctx, name, value string, age int) {
	c.Cookie(&fiber.Cookie{Name: name, Value: value, Secure: true, HTTPOnly: true, SameSite: "Strict", Path: "/", MaxAge: age})
}
func (p *tenantPortal) mount(app *fiber.App) {
	g := app.Group("/portal", func(c fiber.Ctx) error {
		c.Set("Cache-Control", "private, no-store")
		c.Set("Referrer-Policy", "no-referrer")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		if len(c.Request().URI().QueryString()) != 0 {
			return c.SendStatus(400)
		}
		if c.Method() != "GET" && c.Method() != "HEAD" {
			csrf := c.Cookies(csrfName)
			if c.Get("Origin") != p.origin || len(csrf) < 20 || subtle.ConstantTimeCompare([]byte(csrf), []byte(c.Get("X-CSRF-Token"))) != 1 {
				return c.SendStatus(403)
			}
			if len(c.BodyRaw()) > 8192 || c.Get("Content-Encoding") != "" || !strings.HasPrefix(c.Get("Content-Type"), "application/x-www-form-urlencoded") {
				return c.SendStatus(400)
			}
		}
		return c.Next()
	})
	shell := func(c fiber.Ctx) error {
		c.Set("Cache-Control", "private, no-store")
		c.Set("Referrer-Policy", "no-referrer")
		c.Set("X-Frame-Options", "DENY")
		c.Set("X-Content-Type-Options", "nosniff")
		csrf := c.Cookies(csrfName)
		if len(csrf) != 26 || strings.Trim(csrf, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			csrf = rand.Text()
		}
		portalCookie(c, csrfName, csrf, int(tenancy.SessionTTL.Seconds()))
		nonce := rand.Text()
		c.Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; img-src blob:; frame-src 'self'; connect-src 'self' "+strings.Replace(p.origin, "https://", "wss://", 1)+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		c.Type("html", "utf-8")
		return c.SendString(strings.NewReplacer("@@nonce@@", nonce, "@@csrf@@", csrf).Replace(portalHTML))
	}
	app.Get("/", shell)
	g.Get("/", shell)
	g.Post("/enroll", func(c fiber.Ctx) error {
		if !p.attempts.Allow() {
			return c.SendStatus(429)
		}
		if p.registry.Enroll(c.FormValue("login"), c.FormValue("invite"), c.FormValue("password")) != nil {
			return c.SendStatus(400)
		}
		return c.SendStatus(204)
	})
	g.Post("/login", func(c fiber.Ctx) error {
		subject, ok := p.Authenticate(c.FormValue("login"), c.FormValue("password"))
		if !ok {
			return c.SendStatus(401)
		}
		token, err := p.registry.Session(subject)
		if err != nil {
			return c.SendStatus(503)
		}
		portalCookie(c, sessionName, token, int(tenancy.SessionTTL.Seconds()))
		return c.SendStatus(204)
	})
	g.Post("/signout", func(c fiber.Ctx) error {
		if p.registry.SignOut(c.Cookies(sessionName)) != nil {
			return c.SendStatus(503)
		}
		portalCookie(c, sessionName, "", -1)
		return c.SendStatus(204)
	})
	g.Get("/me", func(c fiber.Ctx) error {
		a, err := p.registry.Resolve(c.Cookies(sessionName))
		if err != nil {
			return c.SendStatus(401)
		}
		out := fiber.Map{"login": a.Login, "admin": a.Admin, "mcp": p.origin + "/mcp"}
		if a.Admin {
			users, err := p.registry.List()
			if err != nil {
				return c.SendStatus(503)
			}
			items := []fiber.Map{}
			for _, u := range users {
				if !u.Admin {
					items = append(items, fiber.Map{"login": u.Login, "state": u.State})
				}
			}
			out["users"] = items
		}
		return c.JSON(out)
	})
	g.Post("/admin", func(c fiber.Ctx) error {
		a, err := p.registry.Resolve(c.Cookies(sessionName))
		if err != nil || !a.Admin {
			return c.SendStatus(403)
		}
		action, login := c.FormValue("action"), c.FormValue("login")
		list, err := p.registry.List()
		if err != nil {
			return c.SendStatus(503)
		}
		code, err := p.registry.Manage(action, login)
		if err != nil {
			return c.SendStatus(409)
		}
		for _, u := range list {
			if !u.Admin && u.Login == login {
				p.pool.stop(u.ID)
			}
		}
		return c.JSON(fiber.Map{"invite": code})
	})
	// The public API never accepts a workspace path, ID, phone or slot as a
	// routing decision. The only possible destination is the session's worker.
	guest := func(c fiber.Ctx) (*tenantWorker, error) {
		a, err := p.registry.Resolve(c.Cookies(sessionName))
		if err != nil || a.Admin {
			return nil, tenancy.ErrDenied
		}
		return p.pool.get(a)
	}
	for _, action := range []string{"status", "pair", "code", "reconnect", "logout"} {
		handler := func(c fiber.Ctx) error {
			w, err := guest(c)
			if err != nil {
				return c.SendStatus(403)
			}
			return w.forward(c, "/"+action, "")
		}
		if action == "status" {
			g.Get("/"+action, handler)
		} else {
			g.Post("/"+action, handler)
		}
	}
	g.Get("/events", func(c fiber.Ctx) error {
		if !websocket.IsWebSocketUpgrade(c) || c.Get("Origin") != p.origin {
			return c.SendStatus(403)
		}
		w, err := guest(c)
		if err != nil {
			return c.SendStatus(403)
		}
		token := strings.Clone(c.Cookies(sessionName))
		return websocket.New(func(conn *websocket.Conn) {
			defer conn.Close()
			tick := time.NewTicker(5 * time.Second)
			defer tick.Stop()
			for {
				a, e := p.registry.Resolve(token)
				if e != nil || a.Subject != w.subject {
					return
				}
				data, e := w.status()
				if e != nil {
					return
				}
				if _, e = p.registry.Resolve(token); e != nil {
					return
				}
				conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if conn.WriteJSON(data) != nil {
					return
				}
				select {
				case <-w.done:
					return
				case <-tick.C:
				}
			}
		}, websocket.Config{Origins: []string{p.origin}})(c)
	})
	g.Use(func(c fiber.Ctx) error { return c.SendStatus(404) })
}

func (w *tenantWorker) status() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://worker/status", nil)
	res, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, tenancy.ErrDenied
	}
	var data map[string]bool
	err = json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&data)
	return data, err
}

// Browser sessions and explicit API credentials are independent. Never fall
// back to cached Basic credentials for a guest or challenge the browser.
func (p *tenantPortal) ownerAccess(basic fiber.Handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		token := c.Cookies(sessionName)
		site, origin := c.Get("Sec-Fetch-Site"), c.Get("Origin")
		if token == "" && site == "" && origin == "" && c.Get("Authorization") != "" {
			return basic(c)
		}
		c.Set("Cache-Control", "private, no-store")
		account, err := p.registry.Resolve(token)
		if err != nil || !account.Admin {
			return c.SendStatus(401)
		}
		// Some dashboard GETs initiate actions. Require positive same-origin
		// evidence even on reads, and an exact Origin for writes and upgrades.
		socket := websocket.IsWebSocketUpgrade(c)
		read := c.Method() == "GET" || c.Method() == "HEAD"
		if (site != "" && site != "same-origin") || (origin != "" && origin != p.origin) ||
			(origin == "" && (site != "same-origin" || !read || socket)) {
			return c.SendStatus(403)
		}
		if socket {
			session := strings.Clone(token)
			hub.CheckSession(c, func() bool { a, e := p.registry.Resolve(session); return e == nil && a.Admin })
		}
		return c.Next()
	}
}
