package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/mediastore"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/rest/middleware"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	mcpg "github.com/mark3labs/mcp-go/mcp"
)

type transferContextKey struct{}
type transferOwner struct{ Subject, User, Slot, Account, Recipient string }

func owner(ctx context.Context, d *whatsapp.DeviceInstance, phone string) transferOwner {
	return transferOwner{oauth.MCPSubject(ctx), basicauth.UsernameFromContext(ctx), d.ID(), d.JID(), phone}
}

// Each application has its own short-lived capabilities. Only the transfer
// header grants byte access. It cannot authorize an MCP call or send a file.
type Transfers struct {
	TicketPrefix string
	entries      sync.Map
	receipts     sync.Map // token -> immutable sendReceipt, separate from byte access
	path         string
}
type transfer struct {
	sync.Mutex
	owner                    transferOwner
	filename, path, expected string
	size, offset, modified   int64
	file                     *os.File
	digest                   hash.Hash
	expires                  time.Time
	timer                    *time.Timer
	closed                   bool
}

func RegisterTransfers(app *fiber.App, path string) *Transfers {
	r := &Transfers{path: path}
	app.Put(path, middleware.BrowserOriginGuard(), middleware.RejectCompressedBody(), r.put)
	app.Head(path, middleware.BrowserOriginGuard(), r.uploadStatus)
	app.Get(path, r.get)
	app.Hooks().OnPostShutdown(func(error) error {
		r.entries.Range(func(k, v any) bool { t := v.(*transfer); t.Lock(); r.drop(k.(string), t); t.Unlock(); return true })
		return nil
	})
	return r
}
func (r *Transfers) issue(t *transfer) *mcpg.CallToolResult {
	token := r.TicketPrefix + rand.Text() + rand.Text()
	t.Lock()
	defer t.Unlock()
	t.expires = time.Now().Add(15 * time.Minute)
	t.timer = time.AfterFunc(time.Until(t.expires), func() { t.Lock(); defer t.Unlock(); r.drop(token, t) })
	r.entries.Store(token, t)
	method := "GET"
	if t.digest != nil {
		method = "PUT"
	}
	details := map[string]any{"path": r.path, "method": method, "transfer_token": token, "expires_at": t.expires.UTC().Format(time.RFC3339), "filename": t.filename, "file_size": t.size}
	if method == "PUT" {
		details["sha256"] = t.expected
		details["max_block_bytes"] = config.WhatsappSettingMaxVideoSize
		details["recommended_block_bytes"] = min(int64(8<<20), config.WhatsappSettingMaxVideoSize)
	}
	return mcpg.NewToolResultStructured(details,
		"Use HTTPS on the MCP host with X-Transfer-Token. Never put the token in a URL or logs. GET is single-use. PUT raw blocks with Upload-Offset starting at 0. HEAD with the upload token returns Upload-Offset and Upload-Complete. After recipient confirmation send type=document with upload_token and the same phone.")
}
func (r *Transfers) drop(key string, t *transfer) {
	r.entries.Delete(key)
	t.closed = true
	t.timer.Stop()
	if t.file != nil {
		t.file.Close()
		t.file = nil
	}
}

// A successful lookup returns a locked entry.
func (r *Transfers) lock(key string, upload bool) *transfer {
	if r == nil {
		return nil
	}
	v, ok := r.entries.Load(key)
	if !ok {
		return nil
	}
	t := v.(*transfer)
	t.Lock()
	if t.closed || time.Now().After(t.expires) || (t.digest != nil) != upload {
		t.Unlock()
		return nil
	}
	return t
}
func (r *Transfers) prepare(req mcpg.CallToolRequest, who transferOwner) *mcpg.CallToolResult {
	name := strings.TrimSpace(req.GetString("filename", ""))
	size := int64(req.GetInt("file_size", 0))
	sum := strings.ToLower(req.GetString("sha256", ""))
	_, err := hex.DecodeString(sum)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") || size <= 0 || size > config.WhatsAppDocumentBytes || len(sum) != 64 || err != nil {
		return mcpg.NewToolResultError("provide a base filename, positive document size within WhatsApp's limit and hexadecimal SHA-256")
	}
	return r.issue(&transfer{owner: who, filename: name, size: size, expected: sum, digest: sha256.New()})
}

// HEAD is upload-only. Never consume a download ticket on a status probe.
func (r *Transfers) uploadStatus(c fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	t := r.lock(c.Get("X-Transfer-Token"), true)
	if t == nil {
		return c.SendStatus(404)
	}
	defer t.Unlock()
	c.Set("Upload-Offset", strconv.FormatInt(t.offset, 10))
	c.Set("Upload-Complete", strconv.FormatBool(t.offset == t.size))
	return c.SendStatus(204)
}
func (r *Transfers) put(c fiber.Ctx) error {
	key := c.Get("X-Transfer-Token")
	t := r.lock(key, true)
	if t == nil {
		return c.SendStatus(404)
	}
	defer t.Unlock()
	offset, err := strconv.ParseInt(c.Get("Upload-Offset"), 10, 64)
	body := c.BodyRaw()
	if err != nil || offset != t.offset {
		return c.Status(409).JSON(fiber.Map{"offset": t.offset})
	}
	if len(body) == 0 || int64(len(body)) > t.size-offset {
		return c.SendStatus(400)
	}
	if t.file == nil {
		f, err := os.CreateTemp("", "gowa-upload-*")
		if err != nil {
			return c.SendStatus(507)
		}
		// Anonymous staging on the Linux host. Even a crash closes the last handle.
		if err = os.Remove(f.Name()); err != nil {
			f.Close()
			os.Remove(f.Name())
			return c.SendStatus(507)
		}
		t.file = f
	}
	if _, err = t.file.Write(body); err != nil {
		r.drop(key, t)
		return c.SendStatus(507)
	}
	t.digest.Write(body)
	t.offset += int64(len(body))
	if t.offset == t.size && hex.EncodeToString(t.digest.Sum(nil)) != t.expected {
		r.drop(key, t)
		return c.SendStatus(422)
	}
	return c.JSON(fiber.Map{"offset": t.offset, "complete": t.offset == t.size})
}
func (r *Transfers) claim(key string, who transferOwner) (*os.File, string, error) {
	t := r.lock(key, true)
	if t == nil {
		return nil, "", errors.New("invalid or expired upload")
	}
	defer t.Unlock()
	if t.owner != who || t.file == nil || t.offset != t.size {
		return nil, "", errors.New("unavailable or incomplete upload")
	}
	f := t.file
	t.file = nil
	r.receipts.Store(key, sendReceipt{owner: who, state: "sending"})
	r.drop(key, t)
	return f, t.filename, nil
}

type transferStream struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (s *transferStream) Close() error { defer s.cancel(); return s.ReadCloser.Close() }
func (r *Transfers) get(c fiber.Ctx) error {
	if c.Method() != fiber.MethodGet {
		return c.SendStatus(405)
	}
	key := c.Get("X-Transfer-Token")
	t := r.lock(key, false)
	if t == nil {
		return c.SendStatus(404)
	}
	r.drop(key, t)
	t.Unlock()
	// Fiber writes the response stream after the handler returns.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	file, err := mediastore.OpenMedia(ctx, t.path)
	if err != nil {
		cancel()
		return c.SendStatus(410)
	}
	if file.Size != t.size || file.ModTime.UnixNano() != t.modified {
		file.Close()
		cancel()
		return c.SendStatus(410)
	}
	c.Set("Content-Type", "application/octet-stream")
	c.Set("Cache-Control", "private, no-store")
	c.Set("Content-Disposition", "attachment")
	c.Set("X-Content-Type-Options", "nosniff")
	return c.SendStream(&transferStream{file, cancel}, int(file.Size))
}

type sendReceipt struct {
	owner            transferOwner
	state, messageID string
}

func (r *Transfers) finishSend(key string, who transferOwner, id string) {
	state := "unknown"
	if id != "" {
		state = "acknowledged"
	}
	r.receipts.Store(key, sendReceipt{owner: who, state: state, messageID: id})
	time.AfterFunc(15*time.Minute, func() { r.receipts.Delete(key) })
}

func (r *Transfers) documentStatus(key string, who transferOwner) *mcpg.CallToolResult {
	// Read the live ticket first. claim publishes its receipt under the same
	// lock before dropping the ticket, so a concurrent send cannot fall in a gap.
	if t := r.lock(key, true); t != nil {
		defer t.Unlock()
		if t.owner == who {
			state := "uploading"
			if t.offset == t.size {
				state = "staged"
			}
			return mcpg.NewToolResultStructured(map[string]string{"state": state}, "Document upload: "+state+". No send has claimed this ticket.")
		}
	}
	v, ok := r.receipts.Load(key)
	if !ok || v.(sendReceipt).owner != who {
		return mcpg.NewToolResultError("Receipt unavailable. Verify the chat before considering another send.")
	}
	rec := v.(sendReceipt)
	data := map[string]string{"state": rec.state}
	if rec.messageID != "" {
		data["message_id"] = rec.messageID
	}
	return mcpg.NewToolResultStructured(data, "Document send: "+rec.state+". This does not confirm recipient delivery. Do not automatically retry.")
}
