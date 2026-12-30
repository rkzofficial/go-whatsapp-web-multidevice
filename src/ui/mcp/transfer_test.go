package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	message "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	send "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/send"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

type stagedProbe struct {
	send.ISendUsecase
	data []byte
}

func (p *stagedProbe) SendFile(ctx context.Context, r send.FileRequest) (send.GenericResponse, error) {
	if err := validations.ValidateSendFile(ctx, r); err != nil {
		return send.GenericResponse{}, err
	}
	stat, err := r.Staged.Stat()
	if err != nil {
		return send.GenericResponse{}, err
	}
	p.data, err = io.ReadAll(io.NewSectionReader(r.Staged, 0, stat.Size()))
	return send.GenericResponse{MessageID: "ok"}, err
}
func TestTransfer(t *testing.T) {
	app := fiber.New()
	r := RegisterTransfers(app, "/mcp/transfer")
	t.Cleanup(func() { require.NoError(t, app.Shutdown()) })
	run := func(method, token string, offset int, data []byte, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/mcp/transfer", bytes.NewReader(data))
		req.Header.Set("X-Transfer-Token", token)
		req.Header.Set("Upload-Offset", fmt.Sprint(offset))
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, status, res.StatusCode)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return body
	}
	jid := types.NewJID("15550100000", types.DefaultUserServer)
	d := whatsapp.NewDeviceInstance("main", &whatsmeow.Client{Store: &store.Device{ID: &jid}}, nil)
	ctx := whatsapp.ContextWithDevice(t.Context(), d)
	ctx = context.WithValue(ctx, transferContextKey{}, r)
	probe := &stagedProbe{}
	h := InitMcpSend(probe, &stubResolver{})
	payload := bytes.Repeat([]byte("example"), 800000)
	const phone = "15550100001"
	args := map[string]any{"type": "prepare_upload", "phone": phone, "filename": "file.pdf", "file_size": len(payload), "sha256": fmt.Sprintf("%x", sha256.Sum256(payload))}
	denied, err := h.handleSend(ctx, callReq(args))
	require.NoError(t, err)
	require.True(t, denied.IsError)
	ctx = context.WithValue(ctx, inlineMediaAuthKey{}, true)
	issue := func() string {
		res, err := h.handleSend(ctx, callReq(args))
		require.NoError(t, err)
		require.False(t, res.IsError, resultText(t, res))
		return res.StructuredContent.(map[string]any)["transfer_token"].(string)
	}
	check := func(token string, status, offset int, complete bool) {
		t.Helper()
		req := httptest.NewRequest("HEAD", "/mcp/transfer", nil)
		req.Header.Set("X-Transfer-Token", token)
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, status, res.StatusCode)
		require.Contains(t, res.Header.Get("Cache-Control"), "no-store")
		if status == 204 {
			require.Equal(t, fmt.Sprint(offset), res.Header.Get("Upload-Offset"))
			require.Equal(t, fmt.Sprint(complete), res.Header.Get("Upload-Complete"))
		} else {
			require.Empty(t, res.Header.Get("Upload-Offset"))
		}
	}
	token := issue()
	status := func(recipient, want string) {
		t.Helper()
		result, err := h.handleSend(ctx, callReq(map[string]any{"type": "document_status", "phone": recipient, "upload_token": token}))
		require.NoError(t, err)
		if want == "" {
			require.True(t, result.IsError)
			return
		}
		require.False(t, result.IsError)
		require.Equal(t, map[string]string{"state": want}, result.StructuredContent)
	}
	status(phone, "uploading")
	check("", 404, 0, false)
	check(token, 204, 0, false)
	sendFile := func(phone string, fail bool) {
		res, err := h.handleSend(ctx, callReq(map[string]any{"type": "document", "phone": phone, "upload_token": token}))
		require.NoError(t, err)
		require.Equal(t, fail, res.IsError, resultText(t, res))
		if !fail {
			require.Equal(t, "ok", res.StructuredContent.(map[string]string)["message_id"])
		}
	}
	run("GET", token, 0, nil, 404)
	run("PUT", "", 0, []byte("a"), 404)
	run("PUT", token, 0, payload[:3000000], 200)
	run("PUT", token, 0, payload[:1], 409)
	check(token, 204, 3000000, false)
	status(phone, "uploading")
	sendFile(phone, true)
	run("PUT", token, 3000000, payload[3000000:], 200)
	check(token, 204, len(payload), true)
	status(phone, "staged")
	status("15550109999", "")
	status(phone, "staged")
	sendFile("15550109999", true)
	_, _, err = r.claim(token, transferOwner{})
	require.Error(t, err)
	require.Nil(t, probe.data)
	sendFile(phone, false)
	for _, recipient := range []string{phone, "15550109999"} {
		result, err := h.handleSend(ctx, callReq(map[string]any{"type": "document_status", "phone": recipient, "upload_token": token}))
		require.NoError(t, err)
		if recipient != phone {
			require.True(t, result.IsError)
			continue
		}
		require.Equal(t, map[string]string{"state": "acknowledged", "message_id": "ok"}, result.StructuredContent)
	}
	require.Equal(t, payload, probe.data)
	check(token, 404, 0, false)
	sendFile(phone, true)
	token = issue()
	run("PUT", token, 0, payload[:3000000], 200)
	run("PUT", token, 3000000, make([]byte, len(payload)-3000000), 422)
	sendFile(phone, true)
	token = issue()
	entry := r.lock(token, true)
	entry.expires = time.Now().Add(-time.Minute)
	entry.Unlock()
	check(token, 404, 0, false)
	status(phone, "")
	run("PUT", token, 0, []byte("a"), 404)
	prev := config.PathMedia
	config.PathMedia = t.TempDir()
	t.Cleanup(func() { config.PathMedia = prev })
	path := filepath.Join(config.PathMedia, "fixture")
	require.NoError(t, os.WriteFile(path, payload, 0600))
	svc := &stubMessageService{media: message.DownloadMediaResponse{FilePath: path, Filename: "test.pdf"}}
	download := func() string {
		res, err := InitMcpMessage(svc, &stubResolver{}).handleMessage(ctx, callReq(map[string]any{"action": "download_media", "return": "transfer", "phone": phone, "message_id": "one"}))
		require.NoError(t, err)
		require.False(t, res.IsError, resultText(t, res))
		return res.StructuredContent.(map[string]any)["transfer_token"].(string)
	}
	token = download()
	check(token, 404, 0, false)
	status(phone, "")
	run("PUT", token, 0, []byte("a"), 404)
	require.Equal(t, payload, run("GET", token, 0, nil, 200))
	run("GET", token, 0, nil, 404)
	token = download()
	require.NoError(t, os.WriteFile(path, []byte("changed"), 0600))
	run("GET", token, 0, nil, 410)
}

func TestDocumentReceiptUncertainty(t *testing.T) {
	r := new(Transfers)
	who := transferOwner{Subject: "owner"}
	require.True(t, r.documentStatus("key", who).IsError)
	r.receipts.Store("key", sendReceipt{owner: who, state: "sending"})
	require.Equal(t, map[string]string{"state": "sending"}, r.documentStatus("key", who).StructuredContent)
	r.finishSend("key", who, "")
	require.Equal(t, map[string]string{"state": "unknown"}, r.documentStatus("key", who).StructuredContent)
	require.True(t, r.documentStatus("key", transferOwner{Subject: "other"}).IsError)
}

func TestGuestTransferNamespaces(t *testing.T) {
	a, b := fiber.New(), fiber.New()
	for _, app := range []*fiber.App{a, b} {
		t.Cleanup(func() { require.NoError(t, app.Shutdown()) })
	}
	first := RegisterTransfers(a, "/mcp/transfer")
	second := RegisterTransfers(b, "/mcp/transfer")
	first.TicketPrefix = "gw.first."
	second.TicketPrefix = "gw.second."
	payload := []byte("sample")
	req := callReq(map[string]any{"filename": "same.pdf", "file_size": len(payload), "sha256": fmt.Sprintf("%x", sha256.Sum256(payload))})
	issue := func(r *Transfers) string {
		res := r.prepare(req, transferOwner{Slot: "main"})
		require.False(t, res.IsError)
		key := res.StructuredContent.(map[string]any)["transfer_token"].(string)
		require.True(t, strings.HasPrefix(key, r.TicketPrefix))
		return key
	}
	left, right := issue(first), issue(second)
	check := func(app *fiber.App, key string, status int) {
		r := httptest.NewRequest("HEAD", "/mcp/transfer", nil)
		r.Header.Set("X-Transfer-Token", key)
		response, err := app.Test(r)
		require.NoError(t, err)
		defer response.Body.Close()
		require.Equal(t, status, response.StatusCode)
	}
	check(a, left, 204)
	check(b, right, 204)
	check(b, left, 404)
	check(a, right, 404)
	check(a, first.TicketPrefix+strings.TrimPrefix(right, second.TicketPrefix), 404)
}
