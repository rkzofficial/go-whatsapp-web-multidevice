package oauth

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/stretchr/testify/require"
)

func TestTenantConsentBoundToTicket(t *testing.T) {
	d, err := tenancy.New([]tenancy.Tenant{
		{ID: "a", Subject: "alice", Slots: []string{"owned", "offline"}},
		{ID: "b", Subject: "bob", Slots: []string{"private-b"}},
		{ID: "c", Subject: "carol"},
	})
	require.NoError(t, err)
	ids := []string{"private-b", "owned", "orphan"}
	cfg := Config{IssuerURL: testIssuer, ResourceURL: testResource, StorageURI: filepath.Join(t.TempDir(), "test.db"), Tenants: d}
	validate := func(user, password string) bool { return password == "fixture" }
	_, err = New(cfg, validate)
	require.Error(t, err)
	cfg.DeviceIDs = func() []string { return ids }
	srv, err := New(cfg, validate)
	require.NoError(t, err)
	defer srv.Close()
	app := fiber.New()
	defer app.Shutdown()
	srv.RegisterPublic(app)
	id := registerTestClient(t, app)
	verifier := strings.Repeat("x", 43)
	sum := sha256.Sum256([]byte(verifier))
	form := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {testRedirect}, "resource": {testResource}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "username": {"unknown"}, "password": {"fixture"}}
	page := func(status int) string {
		t.Helper()
		resp := postForm(t, app, "/oauth/authorize", form)
		defer resp.Body.Close()
		require.Equal(t, status, resp.StatusCode)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(raw)
	}
	require.NotContains(t, page(http.StatusUnauthorized), "grant_device")
	form.Set("username", "carol")
	require.Contains(t, page(http.StatusOK), "No devices are assigned")
	form.Set("username", "bob")
	require.Contains(t, page(http.StatusOK), `value="private-b"`)
	form.Set("username", "alice")
	first := page(http.StatusOK)
	require.Contains(t, first, `value="owned"`)
	for _, hidden := range []string{"private-b", "orphan", "offline", "all_devices"} {
		require.NotContains(t, first, hidden)
	}
	ticket := consentTokenPattern.FindStringSubmatch(first)
	require.Len(t, ticket, 2)
	form.Set("consent_token", ticket[1])
	form.Del("password")
	form.Set("username", "bob")
	form.Set("grant_scope", ScopeRead)
	form.Set("all_devices", "1")
	require.NotContains(t, page(http.StatusBadRequest), "private-b")
	form.Del("all_devices")
	form["grant_device"] = []string{"owned", "private-b"}
	require.NotContains(t, page(http.StatusBadRequest), "private-b")
	form.Set("grant_device", "owned")
	ids = []string{"private-b"}
	require.NotContains(t, page(http.StatusBadRequest), "private-b")
	ids = []string{"owned", "private-b"}
	resp := postForm(t, app, "/oauth/authorize", form)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	callback, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	pair := exchangeTestCode(t, app, id, callback.Query().Get("code"), verifier, testResource)
	require.Equal(t, ScopeRead+" device:owned", pair.Scope)
	principal, err := srv.store.validateAccessToken(t.Context(), pair.AccessToken, testResource, srv.now())
	require.NoError(t, err)
	require.Equal(t, "alice", principal.Subject)
}

func TestTenantUpgradePreservesAndBoundsExistingTokens(t *testing.T) {
	cfg := Config{IssuerURL: testIssuer, ResourceURL: testResource, StorageURI: filepath.Join(t.TempDir(), "oauth.db"), Usernames: []string{"user"}}
	validate := func(u, p string) bool { return u == "user" && p == "secret" }
	original, err := New(cfg, validate)
	require.NoError(t, err)
	legacy := fiber.New()
	original.RegisterPublic(legacy)
	id := registerTestClient(t, legacy)
	code, verifier := authorizeTestClient(t, legacy, id)
	old := exchangeTestCode(t, legacy, id, code, verifier, testResource)
	require.NoError(t, legacy.Shutdown())
	require.NoError(t, original.Close())
	slots := []string{"existing", "someone-else", "orphan"}
	cfg.DeviceIDs = func() []string { return slots }
	cfg.Tenants, err = tenancy.New([]tenancy.Tenant{
		{ID: "a", Subject: "user", Slots: []string{"existing"}},
		{ID: "b", Subject: "other", Slots: []string{"someone-else"}},
	})
	require.NoError(t, err)
	srv, err := New(cfg, validate)
	require.NoError(t, err)
	defer srv.Close()
	app := fiber.New()
	defer app.Shutdown()
	srv.RegisterPublic(app)
	app.Post("/mcp", srv.MCPAuthMiddleware(validate), adaptor.HTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		grant, ok := MCPGrant(r.Context())
		if !ok || !TenantScoped(r.Context()) || !grant.Allows(ScopeRead) || !grant.AllowsDevice("existing") || grant.AllowsDevice("someone-else") || grant.AllowsDevice("orphan") {
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(204)
	})))
	check := func(token string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/mcp", nil)
		if token == "" {
			req.SetBasicAuth("user", "secret")
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req)
		require.NoError(t, err)
		require.Equal(t, want, resp.StatusCode)
	}
	check("", 401)
	check(old.AccessToken, 204)
	rotated, err := srv.store.rotateRefreshToken(t.Context(), RefreshExchange{ClientID: id, RefreshToken: old.RefreshToken, Resource: testResource}, srv.now(), accessTokenTTL, refreshTokenTTL)
	require.NoError(t, err)
	check(rotated.AccessToken, 204)
	slots = []string{"someone-else"}
	check(rotated.AccessToken, 401)
}
