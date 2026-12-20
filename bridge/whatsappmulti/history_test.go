package bwhatsapp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

// historyMsg builds one history message with a text content.
func historyMsg(id, sender string, fromMe bool, timestamp uint64, text string) *waHistorySync.HistorySyncMsg {
	content := &waE2E.Message{}
	if text != "" {
		content.Conversation = &text
	}

	return &waHistorySync.HistorySyncMsg{
		Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{ID: &id, Participant: &sender, FromMe: &fromMe},
			Message:          content,
			MessageTimestamp: &timestamp,
		},
	}
}

func TestHistoryRecords(t *testing.T) {
	extended := "caption"
	firstChat := testGroup.String()
	secondChat := testPeer.String()

	sync := &waHistorySync.HistorySync{
		Conversations: []*waHistorySync.Conversation{
			{
				ID:   &firstChat,
				Name: new("Grupo Teste"),
				Messages: []*waHistorySync.HistorySyncMsg{
					historyMsg("MSG1", testPeer.String(), false, 1700000000, "hello"),
					historyMsg("MSG2", testOwn.String(), true, 1700000001, ""),
				},
			},
			{
				ID: &secondChat,
				Messages: []*waHistorySync.HistorySyncMsg{
					{Message: &waWeb.WebMessageInfo{
						Key:              &waCommon.MessageKey{ID: new("MSG3"), Participant: new(testPeer.String())},
						Message:          &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &extended}},
						MessageTimestamp: new(uint64(1700000002)),
					}},
				},
			},
		},
	}

	records := historyRecords(sync)
	require.Len(t, records, 3)

	assert.Equal(t, firstChat, records[0].Chat)
	assert.Equal(t, "Grupo Teste", records[0].ChatName)
	assert.Equal(t, "MSG1", records[0].ID)
	assert.Equal(t, "hello", records[0].Text)
	assert.False(t, records[0].FromMe)
	assert.Equal(t, time.Unix(1700000000, 0).UTC(), records[0].Timestamp)

	assert.Equal(t, "MSG2", records[1].ID)
	assert.True(t, records[1].FromMe)
	assert.Empty(t, records[1].Text)

	assert.Equal(t, secondChat, records[2].Chat)
	assert.Equal(t, "caption", records[2].Text)
}

func TestAppendHistoryKeepsOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "history.jsonl")
	records := []HistoryRecord{{ID: "1"}, {ID: "2"}, {ID: "3"}}

	written, err := appendHistory(context.Background(), path, records, 0)
	require.NoError(t, err)
	assert.Equal(t, 3, written)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// A second batch is appended, never replacing the first one.
	written, err = appendHistory(context.Background(), path, records[:1], 0)
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	data, err := os.ReadFile(path) //nolint:gosec // path is a test temporary file
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 4)

	var last HistoryRecord
	require.NoError(t, json.Unmarshal([]byte(lines[3]), &last))
	assert.Equal(t, "1", last.ID)
}

func TestAppendHistoryStopsWhenCanceled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	written, err := appendHistory(ctx, path, []HistoryRecord{{ID: "1"}, {ID: "2"}}, time.Hour)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 0, written)
}
