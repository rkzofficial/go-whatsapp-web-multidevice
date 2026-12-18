package usecase

import (
	"context"
	"testing"
	"time"

	chat "github.com/aldinokemal/go-whatsapp-web-multidevice/domains/chat"
	"github.com/stretchr/testify/require"
)

type historyFixture struct {
	requests []chat.RequestChatHistoryRequest
	advance  bool
}

func (f *historyFixture) HistoryCoverage(_ context.Context, jid string) (chat.HistoryCoverageResponse, error) {
	if jid == "123@g.us" {
		return chat.HistoryCoverageResponse{}, nil
	}
	at := time.Unix(1700000000, 0)
	if f.advance {
		at = at.Add(-time.Duration(len(f.requests)) * time.Hour)
	}
	return chat.HistoryCoverageResponse{HasAnchor: true, OldestID: at.String(), OldestTime: at.Format(time.RFC3339)}, nil
}

func (f *historyFixture) RequestChatHistory(ctx context.Context, req chat.RequestChatHistoryRequest) (chat.RequestChatHistoryResponse, error) {
	info, _ := f.HistoryCoverage(ctx, req.ChatJID)
	f.requests = append(f.requests, req)
	return chat.RequestChatHistoryResponse{AnchorMessageID: info.OldestID, AnchorTimestamp: info.OldestTime}, nil
}

func TestMuseBackfill(t *testing.T) {
	f := &historyFixture{advance: true}
	req := chat.BackfillRequest{ChatJIDs: []string{"123@g.us", "+12025550101", "12025550101@s.whatsapp.net"}, Count: 50, MaxBatches: 2, WaitSeconds: 1}
	results, err := backfill(t.Context(), f, req, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Equal(t, "no_anchor", results[0].Status)
	require.Equal(t, "batch_limit", results[1].Status)
	require.NotEqual(t, results[1].InitialOldestID, results[1].OldestID)
	require.Len(t, f.requests, 2)
	require.Equal(t, 50, f.requests[0].Count)
	// A late phone must not cause repeated requests for the same anchor.
	f = &historyFixture{}
	results, err = backfill(t.Context(), f, req, 20*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, f.requests, 1)
	require.Equal(t, "no_progress", results[1].Status)
	req.ChatJIDs = append(req.ChatJIDs, "invalid")
	_, err = backfill(t.Context(), f, req, time.Millisecond)
	require.Error(t, err)
	require.Len(t, f.requests, 1)
}

type deadlineHistory struct{ historyFixture }

func (*deadlineHistory) HistoryCoverage(ctx context.Context, _ string) (chat.HistoryCoverageResponse, error) {
	<-ctx.Done()
	return chat.HistoryCoverageResponse{}, ctx.Err()
}
func TestHistoryPollDuringDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, reason := waitForOlder(ctx, &deadlineHistory{}, "123@g.us", chat.RequestChatHistoryResponse{AnchorTimestamp: time.Now().Format(time.RFC3339)}, time.Millisecond)
	require.Equal(t, "no_progress", reason)
}
