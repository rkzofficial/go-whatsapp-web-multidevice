package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"path/filepath"

	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	message "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/mediastore"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
)

// Cached paths are only hints. The current account's stored plaintext digest
// and declared length must match before we can serve anything offline.
func (s serviceMessage) cachedDownload(ctx context.Context, req message.DownloadMediaRequest) (message.DownloadMediaResponse, bool) {
	var empty message.DownloadMediaResponse
	cache, ok := s.chatStorageRepo.(storage.MediaCache)
	if !ok {
		return empty, false
	}
	jid, err := utils.ParseJID(req.Phone)
	if err != nil {
		return empty, false
	}
	row, err := s.storedMessageForAction(ctx, jid, req.MessageID)
	if err != nil || row == nil || len(row.FileSHA256) != sha256.Size || row.FileLength == 0 || row.MediaType == "" || req.Inline && row.FileLength > utils.InlineMediaMaxBytes {
		return empty, false
	}
	path, mime, err := cache.CachedMedia(ctx, row.DeviceID, row.ChatJID, row.ID)
	if path == "" || err != nil {
		return empty, false
	}
	file, err := mediastore.OpenMedia(ctx, path)
	if err != nil {
		return empty, false
	}
	defer file.Close()
	if file.Size <= 0 || uint64(file.Size) != row.FileLength {
		return empty, false
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(file, file.Size+1))
	if err != nil || n != file.Size || ctx.Err() != nil || !bytes.Equal(digest.Sum(nil), row.FileSHA256) {
		return empty, false
	}
	return message.DownloadMediaResponse{MessageID: row.ID, MediaType: row.MediaType, Filename: filepath.Base(path), FileSize: n, FilePath: path, MIMEType: mime, Status: "Verified cached attachment", Cached: true}, true
}
