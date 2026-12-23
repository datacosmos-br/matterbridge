package bwhatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var errTest = errors.New("test failure")

func historyMsg(id, participant string, message *waE2E.Message) *waHistorySync.HistorySyncMsg {
	return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{ID: &id, Participant: &participant, FromMe: new(false)},
		Message:          message,
		MessageTimestamp: new(uint64(1700000000)),
	}}
}

func historyOf(chat types.JID, messages ...*waHistorySync.HistorySyncMsg) *historySync {
	return &historySync{
		SyncType:      waHistorySync.HistorySync_FULL.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: new(chat.String()), Name: new(testGroupName), Messages: messages}},
	}
}

// index saves sync as the worker does and indexes it.
func index(t *testing.T, a *archive.Archive, sync *historySync) error {
	t.Helper()

	path := filepath.Join(t.TempDir(), "chunk.pb")

	data, err := proto.Marshal(sync)
	require.NoError(t, err)
	require.NoError(t, writeFileAtomic(path, data))

	owner, err := json.Marshal(historyOwner{ID: testOwn})
	require.NoError(t, err)
	require.NoError(t, writeFileAtomic(ownerPath(path), owner))

	return IndexHistory(context.Background(), a, path)
}

// The same message by history under the LID and live under the phone is one row.
func TestHistoryAndLiveAreOneRow(t *testing.T) {
	for _, historyFirst := range []bool{true, false} {
		b := newCaptureBridge(t)

		live := func() { b.handleMessage(liveEvent(testPeer, testPeer, "M1", textMessage("hello"))) }

		if !historyFirst {
			live()
		}

		sync := historyOf(testPeerLID, historyMsg("M1", "", textMessage("hello")))
		sync.PhoneNumberToLidMappings = []*waHistorySync.PhoneNumberToLIDMapping{
			{PnJID: new(testPeer.String()), LidJID: new(testPeerLID.String())},
		}
		require.NoError(t, index(t, b.capture.archive, sync))

		if historyFirst {
			live()
		}

		got := archived(t, b.capture.archive, testPeer)
		require.Len(t, got, 1)
		assert.Equal(t, testPeer.String(), got[0].Sender)
		assert.Equal(t, got, archived(t, b.capture.archive, testPeerLID))
	}
}

func TestIndexHistory(t *testing.T) {
	b := newCaptureBridge(t)
	peer := testPeer.String()

	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: newMessageKey("", "M1", "", false), EditedMessage: textMessage("after"),
	}}
	deleted := historyMsg("M2", peer, nil)
	deleted.Message.MessageStubType = waWeb.WebMessageInfo_REVOKE.Enum()

	sync := historyOf(testGroup,
		historyMsg("M1", peer, textMessage("before")),
		historyMsg("", peer, textMessage("bad: no id")),
		historyMsg("E1", peer, edit),
		deleted,
		historyMsg("M3", "", textMessage("sender unknown")),
	)

	for range 2 {
		require.Error(t, index(t, b.capture.archive, sync), "the bad message is reported")
	}

	got := map[string]archive.Message{}
	for _, message := range archived(t, b.capture.archive, testGroup) {
		got[message.ID] = message
	}

	require.Len(t, got, 3)
	assert.Equal(t, "after", got["M1"].Text)
	assert.False(t, got["M2"].DeletedAt.IsZero())
	assert.Equal(t, "sender unknown", got["M3"].Text, "content is kept without a sender")
	assert.Empty(t, got["M3"].Sender)

	// A later full copy completes the sender.
	require.NoError(t, index(t, b.capture.archive, historyOf(testGroup, historyMsg("M3", peer, textMessage("sender unknown")))))

	var senders []string

	for _, message := range archived(t, b.capture.archive, testGroup) {
		if message.ID == "M3" {
			assert.Equal(t, "sender unknown", message.Text)

			senders = append(senders, message.Sender)
		}
	}

	assert.Equal(t, []string{peer}, senders)
}

// History has no connection to decrypt with, so an encrypted edit stays as it came.
func TestHistoryKeepsEncryptedEdit(t *testing.T) {
	b := newCaptureBridge(t)
	require.NoError(t, index(t, b.capture.archive, historyOf(testGroup,
		historyMsg("M1", testPeer.String(), textMessage("before")),
		historyMsg("S1", testPeer.String(), secretEdit(waE2E.SecretEncryptedMessage_MESSAGE_EDIT)),
	)))

	got := map[string]archive.Message{}
	for _, message := range archived(t, b.capture.archive, testGroup) {
		got[message.ID] = message
	}

	require.Len(t, got, 2)
	assert.Equal(t, "before", got["M1"].Text)
	assert.True(t, got["M1"].EditedAt.IsZero())
	assert.Equal(t, kindOther, got["S1"].Kind)
	assert.Empty(t, got["S1"].Text)
}

// The reactions of a history message are rows of their own, equal to live ones.
func TestHistoryReactions(t *testing.T) {
	reaction := func(id, participant string, fromMe bool, text string, at int64) *waWeb.Reaction {
		return &waWeb.Reaction{
			Key:  newMessageKey(testGroup.String(), id, participant, fromMe),
			Text: &text, SenderTimestampMS: &at,
		}
	}

	b := newCaptureBridge(t)
	target := historyMsg("M1", testPeer.String(), textMessage("hello"))
	target.Message.Reactions = []*waWeb.Reaction{
		reaction("R1", testPeer.String(), false, "+", 1700000001234), // by the author of the target
		reaction("", testPeer.String(), false, "bad: no id", 1700000001234),
		reaction("R2", "", true, "-", 1700000002345),
		reaction("R3", testAdmin.String(), false, "", 1700000003456), // removed
		reaction("R4", testAdmin.String(), false, "!", 0),
	}

	live := func(id string, sender types.JID, text string) {
		b.capture.live(liveEvent(testGroup, sender, id, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key: newMessageKey(testGroup.String(), "M1", testPeer.String(), false), Text: &text,
		}}))
	}

	for range 2 {
		require.ErrorIs(t, index(t, b.capture.archive, historyOf(testGroup, target)), errHistorySkipped)
	}

	stored := archived(t, b.capture.archive, testGroup)

	got := map[string]archive.Message{}
	for _, message := range stored {
		got[message.ID] = message
	}

	require.Len(t, stored, 5)
	assert.Equal(t, kindText, got["M1"].Kind)
	assert.Equal(t, "hello", got["M1"].Text)

	for id, want := range map[string]struct {
		sender types.JID
		text   string
		at     int64
	}{
		"R1": {testPeer, "+", 1700000001234},
		"R2": {testOwn, "-", 1700000002345},
		"R3": {testAdmin, "", 1700000003456},
		"R4": {testAdmin, "!", 1700000000000}, // without a time it has the one of the target
	} {
		assert.Equal(t, []string{kindReaction, want.sender.String(), want.text, "M1"},
			[]string{got[id].Kind, got[id].Sender, got[id].Text, got[id].ReplyTo}, id)
		assert.Equal(t, want.sender == testOwn, got[id].FromMe, id)
		assert.Equal(t, want.at, got[id].Time.UnixMilli(), id)
	}

	// The live copies of the same reactions, a removed one too, are the same rows.
	live("R1", testPeer, "+")
	live("R2", testOwn, "-")
	live("R3", testAdmin, "")
	assert.Len(t, archived(t, b.capture.archive, testGroup), 5)
}

// A message that whatsmeow can not parse keeps what it carries.
func TestHistoryChangeKeepsUnparsed(t *testing.T) {
	parser := &whatsmeow.Client{Store: &store.Device{ID: &testOwn}}
	image := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: new("c"), DirectPath: new("/i")}}

	for name, test := range map[string]struct {
		participant, sender string
		message             *waE2E.Message
		kind, text          string
	}{
		"sender in the key":  {testPeer.String(), testPeer.String(), image, kindImage, "c"},
		"no sender":          {"", "", image, kindImage, "c"},
		"sender not valid":   {"1:x@s.whatsapp.net", "", image, kindImage, "c"},
		"nothing but a key":  {testPeer.String(), testPeer.String(), nil, kindOther, ""},
		"empty message only": {"", "", new(waE2E.Message), kindOther, ""},
	} {
		web := historyMsg("M1", test.participant, test.message).GetMessage()
		web.Participant = new("1:x@s.whatsapp.net")

		_, err := parser.ParseWebMessage(testGroup, web)
		require.Error(t, err, name)

		change, err := historyChange(parser, testGroup, web)
		require.NoError(t, err, name)
		require.Len(t, change.Messages, 1, name)

		got := change.Messages[0]
		assert.Equal(t, []string{test.sender, test.kind, test.text}, []string{got.Sender, got.Kind, got.Text}, name)
		assert.Equal(t, test.kind == kindImage, got.Media != nil, name)
		assert.Equal(t, test.kind == kindImage, attachment([][]byte{got.Raw}) != nil, name)
		assert.Equal(t, int64(1700000000), got.Time.Unix(), name)
	}
}

func announce(t *testing.T, b *Bwhatsapp, sender types.JID) {
	t.Helper()
	require.True(t, b.handleMessage(announcement(sender)))
}

func announcement(sender types.JID) *events.Message {
	return liveEvent(testOwn, sender, "N/1", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type:                    waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(),
		HistorySyncNotification: &waE2E.HistorySyncNotification{DirectPath: new("/path")},
	}})
}

func filesIn(t *testing.T, w *historyWorker, pattern string) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(w.dir, pattern))
	require.NoError(t, err)

	return files
}

// The server copy and the notification go only after the chunk is on disk.
func TestHistoryWorkerSavesBeforeDeleting(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	w.pause = time.Millisecond

	downloads := 0
	removed := make(chan struct{})

	announce(t, b, testPeer)
	require.Empty(t, filesIn(t, w, "pending/*"), "only the own phone announces history")

	announce(t, b, testOwn)
	require.Len(t, filesIn(t, w, "pending/*.notif"), 1)

	w.start(historySource{
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			downloads++

			if downloads < 3 {
				return nil, errTest
			}

			return historyOf(testGroup, historyMsg("M1", testPeer.String(), textMessage("old"))), nil
		},
		remove: func(context.Context, *waE2E.HistorySyncNotification) error {
			defer close(removed)

			assert.Len(t, filesIn(t, w, "*.pb"), 1)
			assert.Len(t, filesIn(t, w, "*.json"), 1)
			assert.Len(t, filesIn(t, w, "pending/*.notif"), 1)

			return errTest
		},
	})

	select {
	case <-removed:
	case <-time.After(10 * time.Second):
		t.Fatal("the server copy was never deleted")
	}

	w.stop()

	assert.Equal(t, 3, downloads)
	assert.Empty(t, filesIn(t, w, "pending/*"))
	assert.Len(t, archived(t, b.capture.archive, testGroup), 1)

	for _, file := range append(filesIn(t, w, "*.pb"), filesIn(t, w, "*.json")...) {
		info, err := os.Stat(file)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

// A chunk that cannot be downloaded waits for its next try, and one already
// on disk is not downloaded again.
func TestHistoryWorkerResumes(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	w.pause, w.retry = 0, 0
	fail := true
	downloads, removes := 0, 0
	source := historySource{
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			downloads++

			if fail {
				return nil, errTest
			}

			return historyOf(testGroup, historyMsg("M1", testPeer.String(), textMessage("old"))), nil
		},
		remove: func(context.Context, *waE2E.HistorySyncNotification) error { removes++; return nil },
	}

	announce(t, b, testOwn)
	w.drain(context.Background(), source)
	require.Len(t, filesIn(t, w, "pending/*.notif"), 1)
	require.Zero(t, removes)

	fail, downloads = false, 0

	w.drain(context.Background(), source)
	require.Empty(t, filesIn(t, w, "pending/*"))
	assert.Len(t, archived(t, b.capture.archive, testGroup), 1)

	announce(t, b, testOwn)
	w.drain(context.Background(), source)
	assert.Equal(t, 1, downloads)
	assert.Equal(t, 2, removes)
	assert.Empty(t, filesIn(t, w, "pending/*"))
}

func eventuallyIndexed(t *testing.T, b *Bwhatsapp) {
	t.Helper()
	// A listing during the rename of a pending file may miss it, so pending alone proves nothing.
	require.Eventually(t, func() bool {
		return len(archived(t, b.capture.archive, testGroup)) == 1 && len(filesIn(t, b.capture.history, "pending/*")) == 0
	}, 10*time.Second, time.Millisecond)
}

func oldHistory() *historySync {
	return historyOf(testGroup, historyMsg("M1", testPeer.String(), textMessage("old")))
}

// A chunk whose download failed is taken later without a new notification.
func TestHistoryWorkerWakesByItself(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	w.pause, w.retry = 0, time.Millisecond
	downloads := 0

	announce(t, b, testOwn)
	w.start(historySource{ //nolint:exhaustruct_v5
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			downloads++

			if downloads <= downloadAttempts {
				return nil, errTest
			}

			return oldHistory(), nil
		},
		remove: func(context.Context, *waE2E.HistorySyncNotification) error { return nil },
	})
	eventuallyIndexed(t, b)
	w.stop()
	assert.Equal(t, downloadAttempts+1, downloads)
}

// The phone is asked once per back-off step to upload an expired chunk again.
// A request that was not sent does not count.
func TestUnsentRequestForChunkDoesNotCount(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	w.retry = 0

	var sent error

	asked := 0
	source := historySource{ //nolint:exhaustruct_v5
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			return nil, whatsmeow.ErrMediaDownloadFailedWith410
		},
		reupload: func(context.Context, types.MessageID, *waE2E.HistorySyncNotification) error {
			asked++
			return sent
		},
	}

	announce(t, b, testOwn)

	sent = errTest

	for range 2 * historyMaxAsks {
		w.drain(t.Context(), source)
	}

	require.Equal(t, 2*historyMaxAsks, asked)

	sent, asked = nil, 0

	for range 2 * historyMaxAsks {
		w.drain(t.Context(), source)
	}

	assert.Equal(t, historyMaxAsks, asked)
}

func TestHistoryWorkerAsksForExpiredChunk(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	asked := 0
	source := historySource{ //nolint:exhaustruct_v5
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			return nil, whatsmeow.ErrMediaDownloadFailedWith410
		},
		reupload: func(_ context.Context, id types.MessageID, notification *waE2E.HistorySyncNotification) error {
			asked++

			assert.Equal(t, "N/1", id)
			assert.Equal(t, "/path", notification.GetDirectPath())

			return nil
		},
	}

	announce(t, b, testOwn)

	for range 3 {
		w.drain(t.Context(), source)
	}

	assert.Equal(t, 1, asked)
	assert.Len(t, filesIn(t, w, "pending/*.notif"), 1)

	w.retry, w.failed = 0, map[string]retryState{}

	for range 2 {
		w.drain(t.Context(), source)
	}

	assert.Equal(t, historyMaxAsks, asked)

	// Neither more tries nor a restart ask again, and the notification stays.
	w, err := newHistoryWorker(filepath.Dir(w.dir), w.archive, w.log)
	require.NoError(t, err)

	w.retry = 0

	for range 5 {
		w.drain(t.Context(), source)
	}

	assert.Equal(t, historyMaxAsks, asked)
	assert.Len(t, filesIn(t, w, "pending/*.notif"), 1)

	source.download = func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) { return oldHistory(), nil }
	source.remove = func(context.Context, *waE2E.HistorySyncNotification) error { return nil }

	w.drain(t.Context(), source)
	assert.Empty(t, filesIn(t, w, "pending/*"))
}

func TestPostpone(t *testing.T) {
	var state retryState

	for _, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		var delay time.Duration

		state, delay = state.postpone(historyRetry, historyMaxRetry)
		assert.Equal(t, want, delay/time.Minute)
	}
}

// A kill while indexing leaves the chunk and its marker: the next start indexes it.
func TestHistoryWorkerIndexesMarkedChunkAtStart(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	w.retry = 0
	source := historySource{ //nolint:exhaustruct_v5
		own: historyOwner{ID: testOwn},
		download: func(context.Context, *waE2E.HistorySyncNotification) (*historySync, error) {
			sync := oldHistory()
			sync.Conversations[0].Messages = append(sync.Conversations[0].Messages, historyMsg("", testPeer.String(), textMessage("bad: no id")))

			return sync, nil
		},
		remove: func(context.Context, *waE2E.HistorySyncNotification) error { return nil },
	}

	// An archive that cannot store stands for the kill.
	broken, err := archive.Open(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, broken.Close())

	working := w.archive
	w.archive = broken

	announce(t, b, testOwn)
	w.drain(t.Context(), source)
	require.Len(t, filesIn(t, w, "*.pb"), 1)
	require.Empty(t, filesIn(t, w, "pending/*.notif"))

	w.archive = working
	w.failed = map[string]retryState{}
	w.start(historySource{}) //nolint:exhaustruct_v5

	require.Eventually(t, func() bool {
		return len(archived(t, working, testGroup)) == 1
	}, 5*time.Second, time.Millisecond)
	eventuallyIndexed(t, b)
}

// Addresses hold phone numbers, and what is wrong with a chunk goes to the log.
func TestInvalidHistoryAddressIsNotNamed(t *testing.T) {
	b := newCaptureBridge(t)
	invalid := "5511999990001.1.1@s.whatsapp.net"

	var errs indexErrors

	conversation := new(waHistorySync.Conversation)
	conversation.ID = &invalid
	indexConversation(t.Context(), b.capture.archive, nil, conversation, archive.SourceHistory, &errs)
	linkStrings(t.Context(), b.capture.archive, invalid, invalid, &errs)

	require.Len(t, errs.skipped, 2)

	text := errors.Join(errs.skipped...).Error()
	require.Contains(t, text, "address")
	require.NotContains(t, text, "5511999990001")
}
