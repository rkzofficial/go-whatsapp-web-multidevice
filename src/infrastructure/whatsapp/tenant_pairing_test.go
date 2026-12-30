package whatsapp

import (
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

func TestPairingPolicyIncludesRestoredClient(t *testing.T) {
	account := types.NewJID("15550100000", types.DefaultUserServer)
	companion := account
	companion.Device = 7
	client := &whatsmeow.Client{Store: &store.Device{ID: &companion}}
	dm := NewDeviceManager(nil, nil, nil)
	dm.EnsureDefault(NewDeviceInstance("main", client, nil))
	dm.SetPairingPolicy(func(slot, jid string) bool { return slot == "main" && jid == account.String() })
	if client.PrePairCallback == nil || !client.PrePairCallback(companion, "", "") || client.PrePairCallback(types.NewJID("15550100001", types.DefaultUserServer), "", "") {
		t.Fatal("adopted client did not apply canonical account policy")
	}
}
