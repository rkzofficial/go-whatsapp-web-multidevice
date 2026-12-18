package mcp

import (
	"context"
	"errors"
	"testing"

	group "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/group"
	message "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/message"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/ui/mcp/oauth"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/validations"
	"github.com/stretchr/testify/require"
)

type groupProbe struct {
	group.IGroupUsecase
	parent, child string
	linked        bool
}

func (p *groupProbe) CommunityGroups(_ context.Context, parent string) ([]group.CommunityGroup, error) {
	p.parent = parent
	return []group.CommunityGroup{{JID: "456@g.us"}}, nil
}
func (p *groupProbe) SetCommunityLink(_ context.Context, parent, child string, link bool) error {
	p.parent, p.child, p.linked = parent, child, link
	return validations.ValidateCommunity(parent, child, true)
}
func TestMuseManagement(t *testing.T) {
	p := &groupProbe{}
	h := InitMcpGroup(p, &stubResolver{})
	for _, action := range []string{"community_groups", "community_link", "community_unlink"} {
		res, err := h.handleGroup(deviceCtx(), callReq(map[string]any{"action": action, "community_id": "123@g.us", "group_id": "456@g.us"}))
		require.NoError(t, err)
		require.False(t, res.IsError)
		require.Equal(t, "123@g.us", p.parent)
		if action != "community_groups" {
			require.Equal(t, "456@g.us", p.child)
			require.Equal(t, action == "community_link", p.linked)
		}
	}
	require.Error(t, validations.ValidateCommunity("123@g.us", "123@g.us", true))
	require.Error(t, validations.ValidateCommunity("123@g.us", "456@s.whatsapp.net", true))
	require.Equal(t, oauth.ScopeDelete, requiredScope("whatsapp_group", "community_unlink"))
	require.Equal(t, oauth.ScopeManage, requiredScope("whatsapp_user", "set_avatar"))
	u := &stubUserToolService{}
	res, err := InitMcpUser(u, &stubResolver{}).handleUser(deviceCtx(), callReq(map[string]any{"action": "set_avatar", "filename": "me.png", "content_base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="}))
	require.NoError(t, err)
	require.False(t, res.IsError, resultText(t, res))
	require.Equal(t, "set_avatar", u.called)
}

type batchProbe struct {
	message.IMessageUsecase
	ids []string
}

func (p *batchProbe) DownloadMedia(_ context.Context, r message.DownloadMediaRequest) (message.DownloadMediaResponse, error) {
	p.ids = append(p.ids, r.MessageID)
	if r.MessageID == "bad" || !r.Chunked {
		return message.DownloadMediaResponse{}, errors.New("sensitive path")
	}
	return message.DownloadMediaResponse{Filename: "doc"}, nil
}
func TestMuseMediaBatch(t *testing.T) {
	p := &batchProbe{}
	h := InitMcpMessage(p, &stubResolver{})
	args := map[string]any{"action": "download_media_batch", "phone": "123", "message_ids": []string{"a"}}
	denied, err := h.handleMessage(deviceCtx(), callReq(args))
	require.NoError(t, err)
	require.True(t, denied.IsError)
	require.True(t, h.downloadBatch(t.Context(), "123", []string{"one", "one"}).IsError)
	require.Empty(t, p.ids)
	res := h.downloadBatch(t.Context(), "123", []string{"one", "bad", "two"})
	rows := res.StructuredContent.(map[string]any)["data"].([]map[string]any)
	require.Len(t, rows, 3)
	require.Equal(t, "failed", rows[1]["status"])
	require.Equal(t, "saved", rows[2]["status"])
	require.NotContains(t, rows[1], "error")
}
