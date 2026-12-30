package cmd

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
	uimcp "github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/usecase"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
)

// Exercise the real Fiber -> OAuth -> mcp-go -> device resolver path without
// initializing a transport, registry database or WhatsApp session.
func TestTenantMCPDeviceSelection(t *testing.T) {
	dm := whatsapp.NewDeviceManager(nil, nil, nil)
	for _, id := range []string{"mine", "foreign", "unowned"} {
		dm.AddDevice(whatsapp.NewDeviceInstance(id, nil, nil))
	}
	tenants, err := tenancy.New([]tenancy.Tenant{
		{ID: "a", Subject: "user", Slots: []string{"mine"}},
		{ID: "b", Subject: "other", Slots: []string{"foreign"}},
	})
	require.NoError(t, err)
	validate := func(user, password string) bool { return user == "user" && password == "secret" }
	srv, err := oauth.New(oauth.Config{IssuerURL: "https://issuer.example", ResourceURL: "https://issuer.example/mcp", StorageURI: filepath.Join(t.TempDir(), "oauth.db"), DeviceIDs: deviceIDs(dm), Tenants: tenants}, validate)
	require.NoError(t, err)
	defer srv.Close()
	app := fiber.New()
	defer app.Shutdown()
	srv.RegisterPublic(app)
	useMcpOAuthMiddleware(app, srv.MCPAuthMiddleware(validate))
	uimcp.Register(app, dm, uimcp.Deps{App: usecase.NewAppService(dm, nil)})
	token := grantAccessToken(t, app, url.Values{"grant_scope": {"whatsapp:read"}, "grant_device": {"mine"}}, "whatsapp:read device:mine")
	status := func(header, arg string) string {
		t.Helper()
		args := map[string]string{"action": "status"}
		if arg != "" {
			args["device_id"] = arg
		}
		body, err := json.Marshal(args)
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whatsapp_app","arguments":`+string(body)+`}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Device-Id", header)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(raw)
	}
	require.Contains(t, status("", ""), `"device_id":"mine"`)
	require.Contains(t, status("foreign", "mine"), `"device_id":"mine"`)
	for _, id := range []string{"foreign", "unowned", "unknown", "alias@s.whatsapp.net"} {
		require.Contains(t, status(id, ""), "device unavailable for this account")
		require.Contains(t, status("mine", id), "device unavailable for this account")
	}
}
