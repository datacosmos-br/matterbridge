package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"

	"github.com/matterbridge-org/matterbridge/internal/archive"
)

const chat = "15550000001@s.whatsapp.net"

func writeChunk(t *testing.T, raw, name, text string) {
	t.Helper()

	data, err := proto.Marshal(&waHistorySync.HistorySync{ //nolint:exhaustruct_v5
		SyncType: waHistorySync.HistorySync_FULL.Enum(),
		Conversations: []*waHistorySync.Conversation{{ //nolint:exhaustruct_v5
			ID: new(chat),
			Messages: []*waHistorySync.HistorySyncMsg{{ //nolint:exhaustruct_v5
				Message: &waWeb.WebMessageInfo{ //nolint:exhaustruct_v5
					Key: &waCommon.MessageKey{ //nolint:exhaustruct_v5
						RemoteJID: new(chat), FromMe: new(false), ID: new(name),
					},
					MessageTimestamp: proto.Uint64(1_700_000_000),
					Message:          &waE2E.Message{Conversation: new(text)}, //nolint:exhaustruct_v5
				},
			}},
		}},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(raw, name+".pb"), data, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(raw, name+".json"), []byte(`{"id":"15550000009@s.whatsapp.net","lid":""}`), 0o600))
}

func TestReindex(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw")
	require.NoError(t, os.Mkdir(raw, 0o700))
	writeChunk(t, raw, "1", "first")
	require.NoError(t, os.WriteFile(filepath.Join(raw, "2.pb"), []byte("broken"), 0o600))
	writeChunk(t, raw, "3", "third")

	// Twice, as indexing again must change nothing.
	for range 2 {
		count, err := reindex(dir)
		require.Error(t, err, "the broken chunk is reported")
		require.Equal(t, 2, count)
	}

	store, err := archive.Open(dir)
	require.NoError(t, err)

	defer func() { require.NoError(t, store.Close()) }()

	messages, err := store.ReadChat(t.Context(), archive.Classes{archive.ClassReview}, chat, 0, 10)
	require.NoError(t, err)
	require.Len(t, messages, 2)
}

func TestReindexCreatesNothingInWrongDirectory(t *testing.T) {
	dir := t.TempDir()

	_, err := reindex(dir)
	require.ErrorIs(t, err, errNoChunks)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
