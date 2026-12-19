package whatsapp

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/domains/call"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestIncomingLifecycle(t *testing.T) {
	quietLog(t)
	repo := eventTestStore(t)
	me := types.NewADJID("15550100000", 0, 2)
	peer := types.NewJID("15550100001", types.DefaultUserServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me}}
	slot := NewDeviceInstance("slot", client, repo)
	ctx := ContextWithDevice(t.Context(), slot)
	for _, tc := range []struct{ name, reason, prior, want, category string }{
		{"missed", "Missed", "", "missed", "missed"},
		{"unanswered", "no_answer", "", "missed", "no_answer"},
		{"ambiguous timeout", "timeout", "", "", "timeout"},
		{"hangup", "hangup", "", "", "hangup"},
		{"absent", "", "", "", ""},
		{"untrusted", "private-detail", "", "", "other"},
		{"accept before end", "missed", EventTypeCallAccept, "accepted", ""},
		{"reject before end", "missed", EventTypeCallReject, "rejected", ""},
		{"answered elsewhere", "accepted_elsewhere", "", "accepted_elsewhere", "accepted_elsewhere"},
		{"declined", "declined", "", "rejected", "declined"},
		{"auto reject", "missed", "auto", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := types.BasicCallMeta{From: peer, CallCreator: peer, CallID: tc.name, Timestamp: time.Now()}
			offer := &events.CallOffer{BasicCallMeta: meta}
			require.NoError(t, storeIncomingCall(ctx, repo, offer, tc.prior == "auto"))
			if tc.prior != "" && tc.prior != "auto" {
				meta.From = me
				recordCallState(ctx, repo, client, meta, tc.prior, "")
				meta.From = peer
			}
			recordCallState(ctx, repo, client, meta, EventTypeCallTerminate, safeCallReason(tc.reason))
			require.NoError(t, storeIncomingCall(ctx, repo, offer, false))
			row, err := repo.GetMessageByIDChatAndDevice(me.ToNonAD().String(), peer.String(), "call:"+meta.CallID)
			require.NoError(t, err)
			require.NotNil(t, row)
			var info call.CallMetadata
			require.NoError(t, json.Unmarshal([]byte(row.CallMetadata), &info))
			require.Equal(t, tc.want, info.Outcome)
			require.Equal(t, tc.category, info.TerminationReason)
			require.Equal(t, tc.prior == "auto", info.AutoRejected)
			require.NotContains(t, row.CallMetadata, "private-detail")
			if tc.name == "missed" {
				require.Equal(t, "accepted", recordCallState(ctx, repo, client, meta, EventTypeCallAccept, ""))
			}
		})
	}
}

func TestIncomingLifecycleScopeAndSync(t *testing.T) {
	quietLog(t)
	repo := eventTestStore(t)
	me := types.NewADJID("15550100000", 0, 2)
	peer := types.NewJID("15550100001", types.DefaultUserServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me}}
	slot := NewDeviceInstance("slot", client, repo)
	ctx := ContextWithDevice(t.Context(), slot)
	meta := types.BasicCallMeta{From: peer, CallCreator: peer, CallID: "fixture", Timestamp: time.Now().UTC().Truncate(time.Second)}
	offer := &events.CallOffer{BasicCallMeta: meta}
	require.Equal(t, "unmatched", recordCallState(ctx, repo, client, meta, EventTypeCallTerminate, "missed"))
	require.NoError(t, storeIncomingCall(ctx, repo, offer, false))
	other := meta
	other.CallCreator = types.NewJID("15550100002", types.DefaultUserServer)
	require.Equal(t, "unmatched", recordCallState(ctx, repo, client, other, EventTypeCallTerminate, "missed"))
	other = meta
	other.GroupJID = types.NewJID("123", types.GroupServer)
	require.Equal(t, "unmatched", recordCallState(ctx, repo, client, other, EventTypeCallTerminate, "missed"))
	id := me.ToNonAD().String()
	page, err := repo.MessageChanges(ctx, id, "", 10)
	require.NoError(t, err)
	got := captureDeviceWebhooks(t)
	handleClientEvent(ctx, slot, client, &events.CallTerminate{BasicCallMeta: meta, Reason: "missed"})
	require.Equal(t, EventTypeCallTerminate, recvWebhook(t, got).body["event"])
	after, err := repo.MessageChanges(ctx, id, page.Next, 10)
	require.NoError(t, err)
	require.Len(t, after.Changes, 1)
	require.Equal(t, "call:fixture", after.Changes[0].MessageID)
	record := &waSyncAction.CallLogRecord{CallID: new("fixture"), StartTime: new(meta.Timestamp.UnixMilli()), CallCreatorJID: new(peer.String()), IsIncoming: new(true), CallResult: waSyncAction.CallLogRecord_CONNECTED.Enum()}
	storeSyncedCall(ctx, repo, client, record)
	require.Equal(t, "preserved", recordCallState(ctx, repo, client, meta, EventTypeCallTerminate, "missed"))
	require.NoError(t, storeIncomingCall(ctx, repo, offer, false))
	row, err := repo.GetMessageByIDChatAndDevice(id, peer.String(), "call:fixture")
	require.NoError(t, err)
	require.Contains(t, row.CallMetadata, `"outcome":"connected"`)
	require.Contains(t, row.CallMetadata, `"source":"sync"`)
}

func TestLikelyMissedWindow(t *testing.T) {
	for _, tc := range []struct {
		secs         int
		reason, want string
	}{
		{-1, "", ""}, {0, "", ""}, {4, "", ""}, {29, "", ""}, {30, "", "likely_missed"},
		{34, "", "likely_missed"}, {46, "", "likely_missed"}, {60, "", "likely_missed"}, {61, "", ""},
		{46, "timeout", ""}, {46, "hangup", ""}, {46, "other", ""}, {46, "missed", "missed"},
	} {
		var info call.CallMetadata
		transitionCall(&info, EventTypeCallTerminate, tc.reason, time.Duration(tc.secs)*time.Second)
		require.Equal(t, tc.want, info.Outcome, "seconds=%d reason=%s", tc.secs, tc.reason)
	}
	for _, info := range []call.CallMetadata{{AutoRejected: true}, {Source: "sync", Outcome: "connected"}, {Source: "lifecycle", Outcome: "accepted"}, {Source: "lifecycle", Outcome: "rejected"}, {Source: "lifecycle", Outcome: "missed"}, {Source: "lifecycle"}} {
		require.Empty(t, transitionCall(&info, EventTypeCallTerminate, "", 46*time.Second))
	}
}

func TestLikelyMissedCorrection(t *testing.T) {
	quietLog(t)
	repo := eventTestStore(t)
	me := types.NewADJID("15550100000", 0, 2)
	peer := types.NewJID("15550100001", types.DefaultUserServer)
	client := &whatsmeow.Client{Store: &store.Device{ID: &me}}
	slot := NewDeviceInstance("slot", client, repo)
	ctx := ContextWithDevice(t.Context(), slot)
	for _, tc := range []struct{ event, want string }{{EventTypeCallAccept, "accepted"}, {EventTypeCallReject, "rejected"}, {EventTypeCallTerminate, "missed"}, {"sync", "connected"}} {
		meta := types.BasicCallMeta{From: peer, CallCreator: peer, CallID: tc.want, Timestamp: time.Now().UTC().Truncate(time.Second)}
		offer := &events.CallOffer{BasicCallMeta: meta}
		require.NoError(t, storeIncomingCall(ctx, repo, offer, false))
		meta.Timestamp = meta.Timestamp.Add(46 * time.Second)
		require.Equal(t, "likely_missed", recordCallState(ctx, repo, client, meta, EventTypeCallTerminate, ""))
		require.Equal(t, "preserved", recordCallState(ctx, repo, client, meta, EventTypeCallTerminate, ""))
		check := func(want string) {
			row, err := repo.GetMessageByIDChatAndDevice(me.ToNonAD().String(), peer.String(), "call:"+meta.CallID)
			require.NoError(t, err)
			require.NotNil(t, row)
			var info call.CallMetadata
			require.NoError(t, json.Unmarshal([]byte(row.CallMetadata), &info))
			require.Equal(t, want, info.Outcome)
		}
		check("likely_missed")
		if tc.event == "sync" {
			storeSyncedCall(ctx, repo, client, &waSyncAction.CallLogRecord{CallID: &meta.CallID, StartTime: new(offer.Timestamp.UnixMilli()), CallCreatorJID: new(peer.String()), IsIncoming: new(true), CallResult: waSyncAction.CallLogRecord_CONNECTED.Enum()})
		} else {
			reason := ""
			if tc.event == EventTypeCallTerminate {
				reason = "missed"
			}
			require.Equal(t, tc.want, recordCallState(ctx, repo, client, meta, tc.event, reason))
		}
		check(tc.want)
	}
}
