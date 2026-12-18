package utils

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/util/cbcutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
)

const (
	// mediaHMACLength matches whatsmeow: encrypted media ends with a 10-byte HMAC.
	mediaHMACLength = 10
	// aesBlockSize is the most PKCS#7 padding can add to the plaintext.
	aesBlockSize = 16
)

// ErrInvalidReuploadedMediaHMAC means the re-uploaded file was not encrypted
// with the message's media key, so it cannot be trusted.
var ErrInvalidReuploadedMediaHMAC = errors.New("re-uploaded media failed HMAC validation")

var errFileTooLarge = errors.New("file size exceeds the maximum download limit")

// ReuploadedMedia is a stored re-uploaded file plus the integrity metadata of
// the copy the phone actually uploaded, which can differ from the original.
type ReuploadedMedia struct {
	ExtractedMedia
	FileSHA256    []byte
	FileEncSHA256 []byte
	FileLength    uint64
}

// mediaDownloader is the part of whatsmeow's internals used to fetch media
// with the client's own hosts, HTTP client, proxy and headers.
type mediaDownloader interface {
	RefreshMediaConn(ctx context.Context, force bool) (*whatsmeow.MediaConn, error)
	DoMediaDownloadRequest(ctx context.Context, url string) (*http.Response, error)
}

// DownloadReuploadedMedia downloads media from the direct path the phone
// returned after a re-upload. The phone can re-upload a slightly different
// copy than the file first sent, which whatsmeow's Download rejects because
// the hashes no longer match the message. The file is instead authenticated
// with the HMAC derived from the message's media key, which only the message
// participants hold, and its hashes are computed from the downloaded copy.
// The request goes through whatsmeow's media hosts and HTTP client, so
// WHATSAPP_PROXY and whatsmeow's request headers apply.
func DownloadReuploadedMedia(ctx context.Context, client *whatsmeow.Client, directPath string, mediaFile whatsmeow.DownloadableMessage, storageLocation string) (ReuploadedMedia, error) {
	if client == nil {
		return ReuploadedMedia{}, whatsmeow.ErrClientIsNil
	}
	return downloadReuploadedMedia(ctx, client.DangerousInternals(), directPath, mediaFile, storageLocation)
}

func downloadReuploadedMedia(ctx context.Context, downloader mediaDownloader, directPath string, mediaFile whatsmeow.DownloadableMessage, storageLocation string) (ReuploadedMedia, error) {
	if mediaFile == nil {
		return ReuploadedMedia{}, errors.New("media message is missing")
	}
	if !strings.HasPrefix(directPath, "/") || strings.HasPrefix(directPath, "//") {
		return ReuploadedMedia{}, fmt.Errorf("invalid media direct path: %q", directPath)
	}

	mediaType := whatsmeow.GetMediaType(mediaFile)
	if ctx.Value(diskDocumentKey{}) == true && inlineMediaType(ctx) == "" && mediaType == whatsmeow.MediaDocument {
		return recoverDiskDocument(ctx, downloader, directPath, mediaFile, storageLocation)
	}
	var encrypted []byte
	err := fetchEncryptedMedia(ctx, downloader, directPath, mediaFile.GetFileEncSHA256(), mediaType, func(body io.Reader) error {
		var err error
		encrypted, err = io.ReadAll(body)
		return err
	})
	if err != nil {
		if inlineType := inlineMediaType(ctx); inlineType != "" && errors.Is(err, errFileTooLarge) && config.WhatsappSettingMaxDownloadSize >= InlineMediaMaxBytes {
			return ReuploadedMedia{}, InlineMediaSizeError(inlineType, InlineMediaMaxBytes+1, true)
		}
		return ReuploadedMedia{}, err
	}
	// Hash before decrypting: cbcutil.Decrypt works in place on this buffer.
	fileEncSHA256 := sha256.Sum256(encrypted)

	data, err := decryptAuthenticatedMedia(encrypted, mediaFile.GetMediaKey(), mediaType)
	if err != nil {
		return ReuploadedMedia{}, err
	}
	if inlineType := inlineMediaType(ctx); inlineType != "" && len(data) > InlineMediaMaxBytes {
		return ReuploadedMedia{}, InlineMediaSizeError(inlineType, uint64(len(data)), false)
	}
	extracted, err := storeExtractedMedia(ctx, storageLocation, mediaFile, data)
	if err != nil {
		return ReuploadedMedia{}, err
	}

	fileSHA256 := sha256.Sum256(data)
	return ReuploadedMedia{
		ExtractedMedia: extracted,
		FileSHA256:     fileSHA256[:],
		FileEncSHA256:  fileEncSHA256[:],
		FileLength:     uint64(len(data)),
	}, nil
}

// fetchEncryptedMedia retries host failures. The sink starts at zero on every attempt.
func fetchEncryptedMedia(ctx context.Context, downloader mediaDownloader, directPath string, fileEncSHA256 []byte, mediaType whatsmeow.MediaType, sink func(io.Reader) error) error {
	mediaConn, err := downloader.RefreshMediaConn(ctx, false)
	if err != nil {
		return fmt.Errorf("failed to refresh media connections: %w", err)
	}
	if mediaConn == nil || len(mediaConn.Hosts) == 0 {
		return errors.New("no media hosts available")
	}
	query := reuploadedMediaQuery(directPath, fileEncSHA256, mediaType)
	for _, host := range mediaConn.Hosts {
		var resp *http.Response
		resp, err = downloader.DoMediaDownloadRequest(ctx, "https://"+host.Hostname+directPath+query)
		if err == nil {
			body := &io.LimitedReader{R: resp.Body, N: downloadWireLimit(ctx, true) + 1}
			err = sink(body)
			resp.Body.Close()
			if body.N == 0 {
				return errFileTooLarge
			}
			if err == nil {
				return nil
			}
		}
		if ctx.Err() != nil || isFinalMediaFetchError(err) {
			break
		}
	}
	return fmt.Errorf("failed to fetch re-uploaded media: %w", err)
}

// A phone can upload a different copy. Authenticate the entire ciphertext
// before decrypting in place and publish only after computing both new hashes.
func recoverDiskDocument(ctx context.Context, downloader mediaDownloader, path string, media whatsmeow.DownloadableMessage, dir string) (ReuploadedMedia, error) {
	var result ReuploadedMedia
	if len(media.GetMediaKey()) == 0 {
		return result, errors.New("media key is missing")
	}
	extracted, err := storeDownloadedMedia(ctx, dir, media, func(file *os.File) error {
		wire := sha256.New()
		var size int64
		err := fetchEncryptedMedia(ctx, downloader, path, media.GetFileEncSHA256(), whatsmeow.MediaDocument, func(body io.Reader) error {
			if err := file.Truncate(0); err != nil {
				return err
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return err
			}
			wire.Reset()
			var err error
			size, err = io.Copy(io.MultiWriter(file, wire), body)
			return err
		})
		if err != nil {
			return err
		}
		n := size - mediaHMACLength
		if n <= 0 {
			return whatsmeow.ErrTooShortFile
		}
		mac := make([]byte, mediaHMACLength)
		if _, err = file.ReadAt(mac, n); err != nil {
			return err
		}
		iv, key, err := authenticatedMediaKeys(io.NewSectionReader(file, 0, n), mac, media.GetMediaKey(), whatsmeow.MediaDocument)
		if errors.Is(err, whatsmeow.ErrInvalidMediaHMAC) {
			return ErrInvalidReuploadedMediaHMAC
		}
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = file.Truncate(n); err != nil {
			return err
		}
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err = cbcutil.DecryptFile(key, iv, file); err != nil {
			return err
		}
		plain := sha256.New()
		length, err := io.Copy(plain, io.NewSectionReader(file, 0, n))
		if err != nil {
			return err
		}
		if length > downloadBudget(ctx) {
			return errFileTooLarge
		}
		result.FileLength = uint64(length)
		result.FileSHA256 = plain.Sum(nil)
		result.FileEncSHA256 = wire.Sum(nil)
		return ctx.Err()
	})
	if err != nil {
		return ReuploadedMedia{}, err
	}
	result.ExtractedMedia = extracted
	return result, nil
}

// IsExpiredMediaError reports whether a download failed because the media is
// no longer on WhatsApp's servers (403, 404 or 410), which is the case the
// phone can fix by re-uploading the file.
func IsExpiredMediaError(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410)
}

// isFinalMediaFetchError reports errors another host would not fix: the file
// is gone or too large.
func isFinalMediaFetchError(err error) bool {
	return errors.Is(err, errFileTooLarge) || IsExpiredMediaError(err)
}

// reuploadedMediaQuery appends the parameters whatsmeow adds to media
// download URLs: the stored ciphertext hash, the MMS type and the marker.
func reuploadedMediaQuery(directPath string, fileEncSHA256 []byte, mediaType whatsmeow.MediaType) string {
	separator := "&"
	if !strings.Contains(directPath, "?") {
		separator = "?"
	}
	return fmt.Sprintf("%shash=%s&mms-type=%s&__wa-mms=", separator,
		base64.URLEncoding.EncodeToString(fileEncSHA256), reuploadedMediaMMSType[mediaType])
}

// reuploadedMediaMMSType mirrors whatsmeow's media type to MMS type mapping
// for the media kinds GOWA downloads.
var reuploadedMediaMMSType = map[whatsmeow.MediaType]string{
	whatsmeow.MediaImage:    "image",
	whatsmeow.MediaAudio:    "audio",
	whatsmeow.MediaVideo:    "video",
	whatsmeow.MediaDocument: "document",
}

// decryptAuthenticatedMedia validates the trailing HMAC and decrypts the file,
// without comparing it to the hashes recorded in the original message.
func decryptAuthenticatedMedia(encrypted, mediaKey []byte, mediaType whatsmeow.MediaType) ([]byte, error) {
	if len(mediaKey) == 0 {
		return nil, errors.New("media key is missing")
	}
	if len(encrypted) <= mediaHMACLength {
		return nil, whatsmeow.ErrTooShortFile
	}
	ciphertext, mac := encrypted[:len(encrypted)-mediaHMACLength], encrypted[len(encrypted)-mediaHMACLength:]
	iv, cipherKey, err := authenticatedMediaKeys(bytes.NewReader(ciphertext), mac, mediaKey, mediaType)
	if errors.Is(err, whatsmeow.ErrInvalidMediaHMAC) {
		return nil, ErrInvalidReuploadedMediaHMAC
	}
	if err != nil {
		return nil, err
	}

	data, err := cbcutil.Decrypt(cipherKey, iv, ciphertext)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt re-uploaded media: %w", err)
	}
	return data, nil
}

// authenticatedMediaKeys verifies the ciphertext before in-place decryption.
func authenticatedMediaKeys(ciphertext io.Reader, mac, mediaKey []byte, mediaType whatsmeow.MediaType) (iv, cipherKey []byte, err error) {
	// mediaType is whatsmeow's HKDF info label, e.g. "WhatsApp Image Keys".
	expanded := hkdfutil.SHA256(mediaKey, nil, []byte(mediaType), 112)
	iv, cipherKey, macKey := expanded[:16], expanded[16:48], expanded[48:80]
	h := hmac.New(sha256.New, macKey)
	h.Write(iv)
	if _, err = io.Copy(h, ciphertext); err != nil {
		return nil, nil, err
	}
	if !hmac.Equal(h.Sum(nil)[:mediaHMACLength], mac) {
		return nil, nil, whatsmeow.ErrInvalidMediaHMAC
	}
	return iv, cipherKey, nil
}
