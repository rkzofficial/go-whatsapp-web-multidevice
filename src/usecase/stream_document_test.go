package usecase

import (
	"context"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"io"
	"os"
	"testing"
)

type documentProbe struct {
	t          *testing.T
	newsletter bool
}

func (p documentProbe) UploadReader(_ context.Context, r io.Reader, w io.ReadWriteSeeker, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	require.False(p.t, p.newsletter)
	require.Same(p.t, r, w)
	return p.consume(r, kind)
}
func (p documentProbe) UploadNewsletterReader(_ context.Context, r io.ReadSeeker, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	require.True(p.t, p.newsletter)
	return p.consume(r, kind)
}
func (p documentProbe) consume(r io.Reader, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	require.Equal(p.t, whatsmeow.MediaDocument, kind)
	n, err := io.Copy(io.Discard, r)
	return whatsmeow.UploadResponse{FileLength: uint64(n)}, err
}

func TestStreamedDocumentUpload(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "stage")
	require.NoError(t, err)
	defer f.Close()
	_, err = f.WriteString("%PDF-1.7")
	require.NoError(t, err)
	require.NoError(t, f.Truncate(51<<20))
	for _, server := range []string{types.DefaultUserServer, types.NewsletterServer} {
		upload, name, head, err := uploadStagedDocument(t.Context(), documentProbe{t, server == types.NewsletterServer}, f, "report", types.NewJID("123", server))
		require.NoError(t, err)
		require.EqualValues(t, 51<<20, upload.FileLength)
		require.Len(t, head, 512)
		require.Equal(t, "application/pdf", resolveDocumentMIME(name, head))
	}
}

func TestDocumentStageCleanupOnRefusal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	_, _, _, err := streamDocument(t.Context(), nil, "https://127.0.0.1/private?signature=secret", types.EmptyJID)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
