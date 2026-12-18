package whatsapp

import (
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"testing"
	"time"
)

func TestListObservations(t *testing.T) {
	now := time.Now()
	jid := types.NewJID("123", types.DefaultUserServer)
	label, ok := listObservation(&events.LabelEdit{Timestamp: now, LabelID: "l", FromFullSync: true, Action: &waSyncAction.LabelEditAction{Name: new("Project")}})
	require.True(t, ok)
	require.Equal(t, "Project", label.Name)
	item, ok := listObservation(&events.LabelAssociationMessage{Timestamp: now, JID: jid, LabelID: "l", MessageID: "one", Action: &waSyncAction.LabelAssociationAction{Labeled: new(false)}})
	require.True(t, ok)
	require.True(t, item.Removed)
	require.Equal(t, "one", item.MessageID)
	_, ok = listObservation(&events.LabelAssociationChat{Timestamp: now, JID: jid, LabelID: "l", Action: &waSyncAction.LabelAssociationAction{}})
	require.False(t, ok)
}
