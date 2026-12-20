package bwhatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
)

// HistoryRecord is one history message stored by the bridge.
type HistoryRecord struct {
	Chat      string    `json:"chat"`
	ChatName  string    `json:"chat_name,omitempty"`
	Sender    string    `json:"sender,omitempty"`
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	FromMe    bool      `json:"from_me"`
	Text      string    `json:"text,omitempty"`
}

// historyRecords flattens a history sync in the order the phone sent it:
// conversations, then their messages.
func historyRecords(sync *waHistorySync.HistorySync) []HistoryRecord {
	var records []HistoryRecord

	for _, conversation := range sync.GetConversations() {
		for _, item := range conversation.GetMessages() {
			info := item.GetMessage()
			if info == nil {
				continue
			}

			key := info.GetKey()

			records = append(records, HistoryRecord{
				Chat:      conversation.GetID(),
				ChatName:  conversation.GetName(),
				Sender:    key.GetParticipant(),
				ID:        key.GetID(),
				Timestamp: unixTimestamp(info.GetMessageTimestamp()),
				FromMe:    key.GetFromMe(),
				Text:      editText(info.GetMessage()),
			})
		}
	}

	return records
}

// unixTimestamp converts a seconds timestamp. The clamp keeps the uint64 to
// int64 conversion bounded (history timestamps are far below the limit).
func unixTimestamp(seconds uint64) time.Time {
	if seconds > math.MaxInt64 {
		seconds = math.MaxInt64
	}

	return time.Unix(int64(seconds), 0).UTC()
}

// appendHistory stores records in path as JSONL (mode 0600), one line at a
// time, pausing throttle between lines. It returns how many were written.
func appendHistory(ctx context.Context, path string, records []HistoryRecord, throttle time.Duration) (int, error) {
	dir := filepath.Dir(path)

	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return 0, fmt.Errorf("create history directory %s: %w", dir, err)
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // path is operator configuration
	if err != nil {
		return 0, fmt.Errorf("open history %s: %w", path, err)
	}

	defer func() { _ = file.Close() }()

	written := 0

	for _, record := range records {
		select {
		case <-ctx.Done():
			return written, ctx.Err()
		default:
		}

		data, err := json.Marshal(record)
		if err != nil {
			return written, fmt.Errorf("encode history record: %w", err)
		}

		_, err = file.Write(append(data, '\n'))
		if err != nil {
			return written, fmt.Errorf("write history: %w", err)
		}

		written++

		if throttle <= 0 {
			continue
		}

		select {
		case <-time.After(throttle):
		case <-ctx.Done():
			return written, ctx.Err()
		}
	}

	return written, nil
}

// handleHistorySync stores history messages one by one. History is never
// relayed: it is a backlog, not a new message.
func (b *Bwhatsapp) handleHistorySync(event *events.HistorySync) {
	path := b.GetString(cfgHistoryFile)
	if path == "" {
		return
	}

	records := historyRecords(event.Data)
	throttle := time.Duration(b.GetInt(cfgHistoryThrottleMS)) * time.Millisecond

	written, err := appendHistory(context.Background(), path, records, throttle)
	if err != nil {
		b.Log.Errorf("Failed to store history in %s: %v", path, err)
		return
	}

	b.Log.Infof("Stored %d history messages in %s", written, path)
}
