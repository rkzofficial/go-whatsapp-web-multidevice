package chatstorage

import (
	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSQLiteContactLabelPurge(t *testing.T)   { testLabelPurge(t, newTestSQLiteRepository(t)) }
func TestPostgresContactLabelPurge(t *testing.T) { testLabelPurge(t, newPostgresTestRepository(t)) }

func testLabelPurge(t *testing.T, r *SQLRepository) {
	req := chat.LabelRequest{ContactLabel: chat.ContactLabel{JID: "123@s.whatsapp.net", Kind: "alias", Value: "Colleague"}}
	for _, acct := range []string{"a", "b"} {
		require.NoError(t, r.ChangeContactLabel(t.Context(), acct, req))
	}
	require.NoError(t, r.PurgeDeviceData("slot", "a"))
	labels, err := r.ContactLabels("a", "")
	require.NoError(t, err)
	require.Empty(t, labels)
	labels, err = r.ContactLabels("b", "")
	require.NoError(t, err)
	require.Equal(t, []chat.ContactLabel{req.ContactLabel}, labels)
}
