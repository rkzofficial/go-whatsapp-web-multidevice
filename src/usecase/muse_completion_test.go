package usecase

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/config"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	storage "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chatstorage"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/group"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/utils"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func TestMuseContactPatch(t *testing.T) {
	req := chat.SaveContactRequest{Phone: "+15550100000", Name: "Ada Test"}
	_, err := contactTarget(req)
	require.Error(t, err)
	req.AccountWide = true
	target, err := contactTarget(req)
	require.NoError(t, err)
	_, err = contactPatch(req, target, types.EmptyJID)
	require.Error(t, err)
	patch, err := contactPatch(req, target, types.NewJID("123", types.HiddenUserServer))
	require.NoError(t, err)
	action := patch.Mutations[0].Value.GetContactAction()
	require.Equal(t, "Ada", action.GetFirstName())
	require.False(t, action.GetSaveOnPrimaryAddressbook())
	require.Equal(t, "123@lid", action.GetLidJID())
	req.Name = "one\ntwo"
	_, err = contactTarget(req)
	require.Error(t, err)
	require.NoError(t, validations.ValidateCreateGroup(t.Context(), group.CreateGroupRequest{Community: true, Title: "Example"}))
	require.Error(t, validations.ValidateCreateGroup(t.Context(), group.CreateGroupRequest{Community: true, Parent: "1@g.us", Title: "Example"}))
}
func TestMuseRecipientAndCache(t *testing.T) {
	f := newScopeFixture(t)
	f.storeChat(t, scopeDeviceA, 0)
	service := NewChatService(f.repo)
	ctx := scopeContext(scopeDeviceA)
	for _, jid := range []string{"15550100001@s.whatsapp.net", "15550100002@s.whatsapp.net"} {
		require.NoError(t, f.repo.ChangeContactLabel(ctx, scopeDeviceA, chat.LabelRequest{ContactLabel: chat.ContactLabel{JID: jid, Kind: "alias", Value: "Ada"}}))
	}
	results, err := service.ResolveRecipient(ctx, "ada", 10, 0)
	require.NoError(t, err)
	require.Len(t, results.Data, 2)
	require.True(t, results.Data[0].Exact)
	results, err = service.ResolveRecipient(scopeContext(scopeDeviceB), "ada", 10, 0)
	require.NoError(t, err)
	require.Empty(t, results.Data)
	for _, jid := range []string{"15550100001-123456@g.us", "215550100001@lid"} {
		require.NoError(t, f.repo.StoreChat(&storage.Chat{DeviceID: scopeDeviceA, JID: jid, Name: jid, LastMessageTime: time.Now()}))
	}
	results, err = service.ResolveRecipient(ctx, "15550100001", 10, 0)
	require.NoError(t, err)
	require.Len(t, results.Data, 1)
	require.Equal(t, "15550100001@s.whatsapp.net", results.Data[0].JID)
	old := config.PathMedia
	config.PathMedia = t.TempDir()
	t.Cleanup(func() { config.PathMedia = old })
	path := filepath.Join(config.PathMedia, "hello")
	payload := []byte("content")
	digest := sha256.Sum256(payload)
	require.NoError(t, os.WriteFile(path, payload, 0600))
	row := &storage.Message{DeviceID: scopeDeviceA, ChatJID: scopeGroup.String(), Sender: scopeMember.String(), Timestamp: time.Now(), ID: "m", MediaType: "document", FileSHA256: digest[:], FileLength: uint64(len(payload))}
	require.NoError(t, f.repo.StoreMessage(row))
	require.NoError(t, f.repo.RememberMedia(ctx, row.DeviceID, row.ChatJID, row.ID, path, "text/plain"))
	req := message.DownloadMediaRequest{Phone: row.ChatJID, MessageID: "m"}
	hit, err := f.service.DownloadMedia(ctx, req)
	require.NoError(t, err)
	require.True(t, hit.Cached)
	_, ok := f.service.cachedDownload(scopeContext(scopeDeviceB), req)
	require.False(t, ok)
	require.NoError(t, os.WriteFile(path, []byte("changed"), 0600))
	_, ok = f.service.cachedDownload(ctx, req)
	require.False(t, ok)
	status, err := service.PurgeLocal(ctx, row.ChatJID, "m", false)
	require.NoError(t, err)
	require.Equal(t, "would_remove_local_message", status)
	status, err = service.PurgeLocal(ctx, row.ChatJID, "m", true)
	require.NoError(t, err)
	require.Equal(t, "local_message_removed", status)
	_, err = service.PruneGroups(ctx, chat.PruneRequest{Confirm: true})
	require.Error(t, err)
}
func TestMuseSelection(t *testing.T) {
	src := &waE2E.Message{ListMessage: &waE2E.ListMessage{Sections: []*waE2E.ListMessage_Section{{Rows: []*waE2E.ListMessage_Row{{RowID: new("row"), Title: new("Lunch")}}}}}}
	row := &storage.Message{ID: "msg", Sender: scopeMember.String(), ContextMetadata: utils.ExtractContextMetadata(src)}
	reply, title, err := selection(row, "row")
	require.NoError(t, err)
	require.Equal(t, "Lunch", title)
	require.Equal(t, "row", reply.GetListResponseMessage().GetSingleSelectReply().GetSelectedRowID())
	require.Equal(t, "msg", reply.GetListResponseMessage().GetContextInfo().GetStanzaID())
	_, _, err = selection(row, "not-offered")
	require.Error(t, err)
	for _, kind := range []string{"button", "template", "quick_reply", "single_select", "cta_url"} {
		row.ContextMetadata = `{"choices":[{"id":"opt","title":"Yes","kind":"` + kind + `"}]}`
		_, _, err = selection(row, "opt")
		if kind == "cta_url" {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
	}
}
