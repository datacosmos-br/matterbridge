package bwhatsapp

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var testPeerLID = types.NewJID("900000000000001", types.HiddenUserServer)

func newCaptureBridge(t *testing.T) *Bwhatsapp {
	t.Helper()

	b := newTestBridge()
	// Relaying a peer message looks up its name; an unknown one reloads the store.
	b.wc = &whatsmeow.Client{Store: &store.Device{Contacts: &store.NoopStore{}, LIDs: &store.NoopStore{}}}

	opened, err := openCapture(t.TempDir(), b.Log)
	require.NoError(t, err)

	opened.received = func(context.Context, types.MessageID) error { return nil }
	b.capture = opened

	t.Cleanup(func() { assert.NoError(t, opened.close()) })

	return b
}

func textMessage(text string) *waE2E.Message {
	return &waE2E.Message{Conversation: &text}
}

// liveEvent builds a received message the way whatsmeow dispatches it.
func liveEvent(chat, sender types.JID, id string, message *waE2E.Message) *events.Message {
	evt := &events.Message{RawMessage: message}
	evt.Info.Chat, evt.Info.Sender, evt.Info.ID = chat, sender, id
	evt.Info.IsFromMe = sender.User == testOwn.User
	evt.Info.IsGroup = chat.Server == types.GroupServer
	evt.Info.Timestamp = time.Unix(1700000000, 0)

	return evt.UnwrapRaw()
}

func archived(t *testing.T, a *archive.Archive, chat types.JID) []archive.Message {
	t.Helper()

	all := archive.Classes{archive.ClassWork, archive.ClassPersonal, archive.ClassReview}
	messages, err := a.ReadChat(context.Background(), all, chat.String(), 0, 100)
	require.NoError(t, err)

	return messages
}

func TestHandleMessageArchivesOwnMessage(t *testing.T) {
	b := newCaptureBridge(t)

	b.handleMessage(liveEvent(testPeer, testOwn, "OWN1", textMessage("mine")))

	got := archived(t, b.capture.archive, testPeer)
	require.Len(t, got, 1)
	assert.Equal(t, "mine", got[0].Text)
	assert.True(t, got[0].FromMe)
	assert.Empty(t, b.Remote, "an own message is not relayed")
}

func TestLiveEditAndDelete(t *testing.T) {
	b := newCaptureBridge(t)
	client := &whatsmeow.Client{Store: &store.Device{ID: &testOwn}}

	for _, id := range []string{"M1", "M2"} {
		b.capture.sent(testOwn, testGroup, id, time.Unix(1700000000, 0), textMessage("before"))
	}

	at := time.Unix(1700000100, 0)
	b.capture.sent(testOwn, testGroup, "E1", at, client.BuildEdit(testGroup, "M1", textMessage("after")))
	b.capture.sent(testOwn, testGroup, "D1", at, client.BuildRevoke(testGroup, types.EmptyJID, "M2"))

	got := map[string]archive.Message{}
	for _, message := range archived(t, b.capture.archive, testGroup) {
		got[message.ID] = message
	}

	require.Len(t, got, 2)
	assert.Equal(t, "after", got["M1"].Text)
	assert.True(t, got["M1"].EditedAt.Equal(at))
	assert.True(t, got["M2"].DeletedAt.Equal(at))
}

// An admin deletes the message of its author, not one of the admin.
func TestRevokeByAdminDeletesMessageOfParticipant(t *testing.T) {
	revoke := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key:  newMessageKey(testGroup.String(), "M1", testPeer.String(), false),
	}}

	change, err := archiveChange(liveEvent(testGroup, testAdmin, "D1", revoke), archive.SourceLive)
	require.NoError(t, err)
	require.Len(t, change.Deletes, 1)
	assert.Equal(t, archive.MessageKey{Chat: testGroup.String(), Sender: testPeer.String(), ID: "M1"}, change.Deletes[0].MessageKey)
}

func TestArchiveChangeIgnores(t *testing.T) {
	keys := &waE2E.Message{
		SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: new("g")},
		MessageContextInfo:           &waE2E.MessageContextInfo{},
	}
	share := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_APP_STATE_SYNC_KEY_SHARE.Enum()}}

	for name, evt := range map[string]*events.Message{
		"status":     liveEvent(types.StatusBroadcastJID, testPeer, "M", textMessage("x")),
		"newsletter": liveEvent(types.NewJID("1", types.NewsletterServer), testPeer, "M", textMessage("x")),
		"group keys": liveEvent(testGroup, testPeer, "M", keys),
		"key share":  liveEvent(testOwn, testOwn, "M", share),
	} {
		change, err := archiveChange(evt, archive.SourceLive)
		require.NoError(t, err, name)
		assert.Empty(t, change, name)
	}
}

func TestMessageContent(t *testing.T) {
	reply := newContextInfo("Q1", testPeer.String())

	for name, test := range map[string]struct {
		message                    *waE2E.Message
		kind, text, replyTo, state string
	}{
		"text":  {textMessage("a"), kindText, "a", "", ""},
		"reply": {&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: new("a"), ContextInfo: reply}}, kindText, "a", "Q1", ""},
		"image": {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: new("c"), ContextInfo: reply}}, kindImage, "c", "Q1", "pending"},
		"video": {&waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: new("c")}}, kindVideo, "c", "", string(archive.MediaSkipped)},
		"audio": {&waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}, kindAudio, "", "", "pending"},
		"stick": {&waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, kindSticker, "", "", string(archive.MediaSkipped)},
		"react": {
			&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: new("+"), Key: newMessageKey("", "T1", "", false)}},
			kindReaction, "+", "T1", "",
		},
		"poll": {&waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: new("p")}}, kindPoll, "Poll: p", "", ""},
		"cont": {&waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: new("n")}}, kindContact, "n", "", ""},
		"loc":  {&waE2E.Message{LocationMessage: &waE2E.LocationMessage{Name: new("l")}}, kindLocation, "l", "", ""},
		"list": {&waE2E.Message{ListMessage: &waE2E.ListMessage{}}, kindOther, "", "", ""},
	} {
		kind, text, replyTo, media := messageContent(test.message)
		state := ""

		if media != nil {
			state = string(media.State)
			assert.Equal(t, test.state == string(archive.MediaSkipped), media.Reason != "", name)
		}

		assert.Equal(t, []string{test.kind, test.text, test.replyTo, test.state}, []string{kind, text, replyTo, state}, name)
	}

	kind, _, media := mediaContent(&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		FileName: new("a.pdf"), Mimetype: new("application/pdf"), FileLength: new(uint64(7)), FileSHA256: []byte{0xab, 0x01},
	}})
	assert.Equal(t, kindDocument, kind)
	assert.Equal(t, &archive.Media{Name: "a.pdf", MIME: "application/pdf", Size: 7, SHA256: "ab01", State: archive.MediaPending}, media)
}

func future(message *waE2E.Message) *waE2E.FutureProofMessage {
	return &waE2E.FutureProofMessage{Message: message}
}

func ephemeral(message *waE2E.Message) *waE2E.Message {
	return &waE2E.Message{EphemeralMessage: future(message)}
}

func TestUnwrapEveryWrapper(t *testing.T) {
	wrapper := future(textMessage("a")).ProtoReflect()
	fields := new(waE2E.Message).ProtoReflect().Descriptor().Fields()
	found := 0

	for i := range fields.Len() {
		field := fields.Get(i)
		if field.Message() == nil || field.Message().FullName() != wrapper.Descriptor().FullName() {
			continue
		}

		found++

		message := new(waE2E.Message)
		message.ProtoReflect().Set(field, protoreflect.ValueOfMessage(wrapper))

		got, edited := unwrap(message)
		assert.Equal(t, "a", got.GetConversation(), field.Name())
		assert.Equal(t, field.Name() == "editedMessage", edited, field.Name())
	}

	assert.Greater(t, found, 25)
}

func TestNestedWrappers(t *testing.T) {
	reply := newContextInfo("Q1", testPeer.String())
	image := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: new("c"), DirectPath: new("/i"), ContextInfo: reply}}
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: new("p")}}
	tooDeep := textMessage("a")

	for range maxWrappers + 1 {
		tooDeep = ephemeral(tooDeep)
	}

	for name, test := range map[string]struct {
		message                   *waE2E.Message
		kind, text, replyTo, file string
	}{
		"view-once around ephemeral": {&waE2E.Message{ViewOnceMessage: future(ephemeral(image))}, kindImage, "c", "Q1", "/i"},
		"album child, own device": {
			&waE2E.Message{AssociatedChildMessage: future(ephemeral(&waE2E.Message{
				DeviceSentMessage: &waE2E.DeviceSentMessage{Message: image},
			}))}, kindImage, "c", "Q1", "/i",
		},
		"poll":     {ephemeral(&waE2E.Message{PollCreationMessageV4: future(poll)}), kindPoll, "Poll: p", "", ""},
		"too deep": {tooDeep, kindOther, "", "", ""},
	} {
		change, err := archiveChange(liveEvent(testGroup, testPeer, "M1", test.message), archive.SourceLive)
		require.NoError(t, err, name)
		require.Len(t, change.Messages, 1, name)

		got := change.Messages[0]
		assert.Equal(t, []string{test.kind, test.text, test.replyTo}, []string{got.Kind, got.Text, got.ReplyTo}, name)
		assert.Equal(t, test.file != "", got.Media != nil, name)

		raw := new(waE2E.Message)
		require.NoError(t, proto.Unmarshal(got.Raw, raw), name)
		assert.True(t, proto.Equal(test.message, raw), name)

		file := attachment([][]byte{got.Raw})
		if test.file == "" {
			assert.Nil(t, file, name)
		} else if assert.NotNil(t, file, name) {
			assert.Equal(t, test.file, file.GetDirectPath(), name)
		}
	}
}

// An edit stays an edit inside other wrappers, live and in history.
func TestNestedEdit(t *testing.T) {
	protocol := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: newMessageKey("", "M1", "", false),
		EditedMessage: ephemeral(textMessage("after")),
	}}
	nested := &waE2E.Message{AssociatedChildMessage: future(ephemeral(&waE2E.Message{EditedMessage: future(protocol)}))}
	bare := &waE2E.Message{AssociatedChildMessage: future(ephemeral(&waE2E.Message{EditedMessage: future(textMessage("after"))}))}
	parser := &whatsmeow.Client{Store: &store.Device{ID: &testOwn}}

	live, err := archiveChange(liveEvent(testGroup, testPeer, "E1", nested), archive.SourceLive)
	require.NoError(t, err)

	history, err := historyChange(parser, testGroup, historyMsg("E1", testPeer.String(), nested).GetMessage())
	require.NoError(t, err)

	wrapped, err := archiveChange(liveEvent(testGroup, testPeer, "M1", bare), archive.SourceLive)
	require.NoError(t, err)

	for _, change := range []archive.Batch{live, history, wrapped} {
		assert.Empty(t, change.Messages)
		require.Len(t, change.Edits, 1)
		assert.Equal(t, "M1", change.Edits[0].ID)
		assert.Equal(t, "after", change.Edits[0].Text)
	}
}

func secretEdit(kind waE2E.SecretEncryptedMessage_SecretEncType) *waE2E.Message {
	return &waE2E.Message{AssociatedChildMessage: future(ephemeral(&waE2E.Message{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{
		TargetMessageKey: newMessageKey(testGroup.String(), "M1", "", true),
		EncPayload:       []byte("sealed"),
		EncIV:            make([]byte, 12),
		SecretEncType:    kind.Enum(),
	}}))}
}

type secretEditCase struct {
	kind    waE2E.SecretEncryptedMessage_SecretEncType
	content *waE2E.Message
	err     error
	absent  bool
	text    string // of the target after the edit, or empty when it does not change
	logged  bool
}

func (test secretEditCase) check(t *testing.T) {
	b := newCaptureBridge(t)

	var output bytes.Buffer

	logger := logrus.New()
	logger.SetOutput(&output)
	b.capture.log = logrus.NewEntry(logger)

	evt := liveEvent(testGroup, testOwn, "S1", secretEdit(test.kind))
	evt.Info.Timestamp = time.Unix(1700000100, 0)
	message, raw := evt.Message, proto.Clone(evt.RawMessage)

	if !test.absent {
		b.capture.decrypt = func(_ context.Context, got *events.Message) (*waE2E.Message, error) {
			assert.NotSame(t, evt, got)
			assert.Equal(t, evt.Info, got.Info)
			assert.Equal(t, []byte("sealed"), got.Message.GetSecretEncryptedMessage().GetEncPayload())

			return test.content, test.err
		}
	}

	b.capture.live(liveEvent(testGroup, testOwn, "M1", textMessage("before")))
	b.capture.live(evt)

	assert.Same(t, message, evt.Message)
	assert.True(t, proto.Equal(raw, evt.RawMessage))

	got := map[string]archive.Message{}
	for _, stored := range archived(t, b.capture.archive, testGroup) {
		got[stored.ID] = stored
	}

	assert.Equal(t, test.logged, bytes.Contains(output.Bytes(), []byte("S1")), output.String())
	assert.NotContains(t, output.String(), "private words")

	if test.text != "" {
		require.Len(t, got, 1)
		assert.Equal(t, test.text, got["M1"].Text)
		assert.True(t, got["M1"].EditedAt.Equal(evt.Info.Timestamp))

		return
	}

	require.Len(t, got, 2)
	assert.Equal(t, "before", got["M1"].Text)
	assert.Equal(t, kindOther, got["S1"].Kind)

	change, err := archiveChange(b.capture.readable(t.Context(), evt), archive.SourceLive)
	require.NoError(t, err)
	require.Len(t, change.Messages, 1)

	kept := new(waE2E.Message)
	require.NoError(t, proto.Unmarshal(change.Messages[0].Raw, kept))
	assert.True(t, proto.Equal(raw, kept), "the raw content is kept")
}

// An encrypted edit changes its target; one that can not be read keeps its own row.
func TestSecretEdit(t *testing.T) {
	const (
		messageEdit = waE2E.SecretEncryptedMessage_MESSAGE_EDIT
		changed     = "changed"
	)

	protocol := func(content *waE2E.Message) *waE2E.Message {
		return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), EditedMessage: content,
		}}
	}
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: new("q")}}

	for name, test := range map[string]secretEditCase{
		"protocol edit":   {kind: messageEdit, content: protocol(textMessage(changed)), text: changed},
		"wrapped edit":    {kind: messageEdit, content: &waE2E.Message{EditedMessage: future(protocol(ephemeral(textMessage(changed))))}, text: changed},
		"bare content":    {kind: messageEdit, content: textMessage(changed), text: changed},
		"poll edit":       {kind: waE2E.SecretEncryptedMessage_POLL_EDIT, content: poll, text: cardPollText},
		"new poll option": {kind: waE2E.SecretEncryptedMessage_POLL_ADD_OPTION, content: textMessage("private words")},
		"failure":         {kind: messageEdit, err: errTest, logged: true},
		"no function":     {kind: messageEdit, absent: true, logged: true},
		"empty content":   {kind: messageEdit, content: protocol(nil), logged: true},
		"unknown content": {kind: messageEdit, content: &waE2E.Message{ListMessage: &waE2E.ListMessage{}}, logged: true},
	} {
		t.Run(name, test.check)
	}
}

func sealedReaction(target string) *waE2E.Message {
	return ephemeral(&waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{
		TargetMessageKey: newMessageKey(testGroup.String(), target, "", true), EncPayload: []byte("sealed"), EncIV: make([]byte, 12),
	}})
}

func TestEncryptedReaction(t *testing.T) {
	const id = "R1"

	for name, test := range map[string]struct {
		target string
		text   string
		err    error
		absent bool
	}{
		"added": {target: "M1", text: "\U0001F44D"}, "removed": {target: "M1"}, "failed": {target: "M1", err: errTest},
		"no connection": {target: "M1", absent: true}, "no target": {text: "\U0001F44D"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCaptureBridge(t)

			var output bytes.Buffer

			logger := logrus.New()
			logger.SetOutput(&output)
			b.capture.log = logrus.NewEntry(logger)

			if !test.absent {
				b.capture.decryptReaction = func(_ context.Context, got *events.Message) (*waE2E.ReactionMessage, error) {
					assert.Equal(t, []byte("sealed"), got.Message.GetEncReactionMessage().GetEncPayload())

					return &waE2E.ReactionMessage{Text: new(test.text)}, test.err
				}
			}

			evt := liveEvent(testGroup, testPeer, id, sealedReaction(test.target))
			assert.True(t, b.capture.live(evt))

			got := archived(t, b.capture.archive, testGroup)
			require.Len(t, got, 1)

			if test.err != nil || test.absent || test.target == "" {
				assert.Equal(t, kindOther, got[0].Kind)
				assert.Contains(t, output.String(), id)
				assert.NotContains(t, output.String(), "sealed")

				return
			}

			assert.Empty(t, output.String())
			assert.NotNil(t, evt.RawMessage.GetEphemeralMessage(), "the event is not changed")

			plain := newCaptureBridge(t)
			reaction := liveEvent(testGroup, testPeer, id, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
				Key: newMessageKey(testGroup.String(), "M1", "", true), Text: new(test.text),
			}})
			reaction.Info = evt.Info
			plain.capture.live(reaction)
			assert.Equal(t, archived(t, plain.capture.archive, testGroup), got)
			assert.Equal(t, kindReaction, got[0].Kind)
			assert.Equal(t, "M1", got[0].ReplyTo)
		})
	}
}

func TestArchiveFailureKeepsRelayAndHidesText(t *testing.T) {
	b := newCaptureBridge(t)
	require.NoError(t, b.capture.close())

	var output bytes.Buffer

	logger := logrus.New()
	logger.SetOutput(&output)
	b.capture.log = logrus.NewEntry(logger)

	b.handleMessage(liveEvent(testGroup, testPeer, "M1", textMessage("private words")))

	assert.Len(t, b.Remote, 1)
	assert.Contains(t, output.String(), "M1")
	assert.Contains(t, output.String(), testGroup.String())
	assert.NotContains(t, output.String(), "private words")
}

func bridgeWithArchiveDir(dir string) *Bwhatsapp {
	b := newTestBridge()
	b.Config.Config = config.NewConfigFromString(b.Log.Logger, []byte("[whatsapp.test]\n"+cfgArchiveDir+"=\""+dir+"\"\n"))

	return b
}

// A paired device relays without its archive, but confirms no history.
func TestArchiveThatDoesNotOpen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	b := bridgeWithArchiveDir(file)
	require.Error(t, b.openArchive(false), "an unpaired device would lose its history")

	b.capture = new(capture)
	require.NoError(t, b.openArchive(true))
	require.Nil(t, b.capture)

	b.wc = &whatsmeow.Client{Store: &store.Device{Contacts: &store.NoopStore{}, LIDs: &store.NoopStore{}}}
	b.captureEvents()
	assert.True(t, b.wc.ManualHistorySyncDownload && b.wc.DisableManualHistorySyncReceipt)
	assert.True(t, b.wc.SynchronousAck && b.wc.EnableDecryptedEventBuffer)

	assert.False(t, b.eventHandler(announcement(testOwn)))
	assert.True(t, b.eventHandler(liveEvent(testGroup, testPeer, "M1", textMessage("hello"))))
	assert.Len(t, b.Remote, 1)
}

// A failed enqueue is not confirmed and asks for a new delivery; a saved
// notification is on disk when it is confirmed.
func TestHistoryIsConfirmedOnlyWhenSaved(t *testing.T) {
	b := newCaptureBridge(t)
	w := b.capture.history
	confirmed := 0
	b.capture.received = func(_ context.Context, id types.MessageID) error {
		confirmed++

		assert.Equal(t, "N/1", id)
		assert.Len(t, filesIn(t, w, "pending/*.notif"), 1)

		return errTest
	}

	pending := w.pending
	w.pending = filepath.Join(pending, "missing")

	assert.False(t, b.eventHandler(announcement(testOwn)))
	assert.Zero(t, confirmed)

	w.pending = pending

	assert.True(t, b.eventHandler(announcement(testOwn)), "the notification is safe without its receipt")
	assert.Equal(t, 1, confirmed)
}

func TestCloseWaitsForCalls(t *testing.T) {
	b := newCaptureBridge(t)
	entered, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	b.capture.received = func(context.Context, types.MessageID) error {
		close(entered)
		<-release

		return nil
	}

	go b.eventHandler(announcement(testOwn))

	<-entered

	go func() {
		assert.NoError(t, b.capture.close())
		close(closed)
	}()

	select {
	case <-closed:
		t.Error("closed during a call")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	<-closed
}

func TestSentMessageWithoutAnswerIsArchived(t *testing.T) {
	b := newCaptureBridge(t)

	b.capture.outcome(testOwn, testGroup, "M1", time.Time{}, textMessage("maybe"), whatsmeow.ErrMessageTimedOut)
	b.capture.outcome(testOwn, testGroup, "M2", time.Time{}, textMessage("refused"), errTest)

	got := archived(t, b.capture.archive, testGroup)
	require.Len(t, got, 1)
	assert.Equal(t, "M1", got[0].ID)
	assert.WithinDuration(t, time.Now(), got[0].Time, time.Minute)
}

func TestUndecryptableMessageIsLogged(t *testing.T) {
	var output bytes.Buffer

	b := newTestBridge()
	b.Log.Logger.SetOutput(&output)

	evt := new(events.UndecryptableMessage)
	evt.Info.Chat, evt.Info.ID = testGroup, "M1"

	assert.True(t, b.eventHandler(evt))
	assert.Contains(t, output.String(), "M1")
	assert.Contains(t, output.String(), testGroup.String())
}

func TestConnectNeedsArchive(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	_, err := openCapture(file, newTestBridge().Log)
	require.Error(t, err)
}

func TestDisconnectWithoutClientClosesArchive(t *testing.T) {
	b := newCaptureBridge(t)
	b.wc = nil

	require.NoError(t, b.Disconnect())
	require.NoError(t, b.Disconnect())
	require.Error(t, b.capture.archive.UpsertChat(context.Background(), "x@g.us", "", archive.ChatGroup))

	b.capture = nil
	require.NoError(t, b.Disconnect())
}

func TestRequestFullHistory(t *testing.T) {
	props := new(waCompanionReg.DeviceProps)

	requestFullHistory(props)

	assert.True(t, props.GetRequireFullSync())
	assert.Equal(t, waCompanionReg.DeviceProps_DESKTOP, props.GetPlatformType())
	assert.Equal(t, uint32(fullSyncDays), props.GetHistorySyncConfig().GetFullSyncDaysLimit())
	assert.Equal(t, uint32(fullSyncSizeMB), props.GetHistorySyncConfig().GetFullSyncSizeMbLimit())
}

// whatsmeow panics on a nonce of the wrong size; such an event is still kept and relayed.
func TestSecretWithWrongNonce(t *testing.T) {
	edit := secretEdit(waE2E.SecretEncryptedMessage_MESSAGE_EDIT)
	edit.GetAssociatedChildMessage().GetMessage().GetEphemeralMessage().GetMessage().GetSecretEncryptedMessage().EncIV = []byte("short")

	reaction := sealedReaction("M1")
	reaction.GetEphemeralMessage().GetMessage().GetEncReactionMessage().EncIV = nil

	for name, message := range map[string]*waE2E.Message{"edit": edit, "reaction": reaction} {
		t.Run(name, func(t *testing.T) {
			b := newCaptureBridge(t)
			b.capture.decrypt = func(_ context.Context, evt *events.Message) (*waE2E.Message, error) {
				secret := evt.Message.GetSecretEncryptedMessage()
				_, err := gcmutil.Decrypt(make([]byte, 32), secret.GetEncIV(), secret.GetEncPayload(), nil)

				return nil, err
			}
			b.capture.decryptReaction = func(_ context.Context, evt *events.Message) (*waE2E.ReactionMessage, error) {
				secret := evt.Message.GetEncReactionMessage()
				_, err := gcmutil.Decrypt(make([]byte, 32), secret.GetEncIV(), secret.GetEncPayload(), nil)

				return nil, err
			}

			require.NotPanics(t, func() { b.capture.live(liveEvent(testGroup, testPeer, "S1", message)) })
			require.Len(t, archived(t, b.capture.archive, testGroup), 1)
		})
	}
}

// An edit to content that has nothing to read does not erase what it replaces.
func TestEditToUnknownContentKeepsText(t *testing.T) {
	unknown := &waE2E.Message{AlbumMessage: new(waE2E.AlbumMessage)}
	protocol := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: newMessageKey("", "M1", "", false), EditedMessage: unknown,
	}}

	for id, edit := range map[string]*waE2E.Message{"E1": protocol, "M1": {EditedMessage: future(unknown)}} {
		b := newCaptureBridge(t)
		b.capture.live(liveEvent(testGroup, testPeer, "M1", textMessage("before")))

		evt := liveEvent(testGroup, testPeer, id, edit)
		evt.Info.Timestamp = evt.Info.Timestamp.Add(time.Minute)
		b.capture.live(evt)

		texts := map[string]string{}
		for _, stored := range archived(t, b.capture.archive, testGroup) {
			texts[stored.ID] = stored.Text
		}

		assert.Equal(t, "before", texts["M1"], id)
	}
}

// Without an archive a sent message is only sent, and a history message without content is only a key.
func TestNothingToArchiveDoesNotPanic(t *testing.T) {
	var none *capture

	require.NotPanics(t, func() { none.outcome(testOwn, testGroup, "M1", time.Now(), textMessage("hi"), nil) })

	evt := liveEvent(testGroup, testPeer, "M1", nil)
	evt.RawMessage, evt.SourceWebMsg = nil, new(waWeb.WebMessageInfo)

	change, err := archiveChange(evt, archive.SourceHistory)
	require.NoError(t, err)
	require.Len(t, change.Messages, 1)
}
