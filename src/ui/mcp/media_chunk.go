package mcp

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"sync"
	"time"

	domainMessage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/infrastructure/whatsapp"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/mediastore"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/gofiber/fiber/v3/middleware/basicauth"
	mcpg "github.com/mark3labs/mcp-go/mcp"
)

// A cursor is private to this process. No file descriptors, media bytes or
// abandoned transfer records survive between calls. Retries can read the same part.
var cursorCipher = sync.OnceValue(func() cipher.AEAD {
	key := make([]byte, 32)
	rand.Read(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return aead
})

type mediaCursor struct {
	Path, Filename, MIME            string
	Offset, Size, Modified, Expires int64
}

const chunkBytes = 384 << 10 // 512 KiB encoded per response, independent of total size

func (h *MessageHandler) mediaChunk(ctx context.Context, device *whatsapp.DeviceInstance, phone, id, cursor string) *mcpg.CallToolResult {
	// resolveDeviceContext and the read-scope check run on every continuation.
	binding, _ := json.Marshal([]string{oauth.MCPSubject(ctx), basicauth.UsernameFromContext(ctx), device.ID(), device.JID(), phone, id})
	var part mediaCursor
	if cursor == "" {
		media, err := h.messageService.DownloadMedia(ctx, domainMessage.DownloadMediaRequest{MessageID: id, Phone: phone, Chunked: true})
		if err != nil {
			return mcpg.NewToolResultError(utils.MediaErrorForLog(err).Error())
		}
		part = mediaCursor{Path: media.FilePath, Filename: media.Filename, MIME: media.MIMEType}
	} else {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return mcpg.NewToolResultError("invalid media cursor")
		}
		plain, err := cursorCipher().Open(nil, nil, data, binding)
		if err != nil || json.Unmarshal(plain, &part) != nil || part.Expires <= time.Now().Unix() {
			return mcpg.NewToolResultError("invalid or expired media cursor")
		}
	}
	file, err := mediastore.OpenMedia(ctx, part.Path)
	if err != nil {
		return mcpg.NewToolResultError("cannot open downloaded media")
	}
	defer file.Close()
	if cursor == "" {
		part.Size, part.Modified = file.Size, file.ModTime.UnixNano()
	} else if file.Size != part.Size || file.ModTime.UnixNano() != part.Modified {
		return mcpg.NewToolResultError("media changed, restart download")
	}
	if part.Offset > 0 {
		if seeker, ok := file.ReadCloser.(io.Seeker); ok {
			_, err = seeker.Seek(part.Offset, io.SeekStart)
		} else {
			_, err = io.CopyN(io.Discard, file, part.Offset)
		}
		if err != nil {
			return mcpg.NewToolResultError("cannot resume media")
		}
	}
	data := make([]byte, min(int64(chunkBytes), part.Size-part.Offset))
	if _, err = io.ReadFull(file, data); err != nil {
		return mcpg.NewToolResultError("cannot read media chunk")
	}
	result := map[string]any{"filename": part.Filename, "mime_type": part.MIME, "file_size": part.Size, "offset": part.Offset, "content_base64": base64.StdEncoding.EncodeToString(data)}
	part.Offset += int64(len(data))
	if part.Offset < part.Size {
		part.Expires = time.Now().Add(15 * time.Minute).Unix()
		raw, err := json.Marshal(part)
		if err != nil {
			return mcpg.NewToolResultError("cannot create media cursor")
		}
		result["next_cursor"] = base64.RawURLEncoding.EncodeToString(cursorCipher().Seal(nil, nil, raw, binding))
	}
	return mcpg.NewToolResultStructured(result, "Media chunk. Decode content_base64 and append at offset. Continue with next_cursor when present.")
}
