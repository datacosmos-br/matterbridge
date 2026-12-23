package bwhatsapp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/sirupsen/logrus"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	fullSyncDays   = 3650
	fullSyncSizeMB = 102400
	// secretNonceSize is the only one whatsmeow decrypts with: it panics on any other.
	secretNonceSize = 12
)

// capture stores what WhatsApp sends and receives in the archive. A nil
// capture, when no archive is configured, ignores everything.
type capture struct {
	archive *archive.Archive
	history *historyWorker
	media   *mediaWorker
	names   *nameWorker
	// backfill asks for the history that pairing did not bring.
	backfill *backfillWorker
	log      *logrus.Entry
	// received tells the phone that a history notification arrived; it never announces it again.
	received func(context.Context, types.MessageID) error
	// decrypt returns the content of a message encrypted with the secret of the one it changes.
	decrypt func(context.Context, *events.Message) (*waE2E.Message, error)
	// decryptReaction returns the reaction that a community group encrypts.
	decryptReaction func(context.Context, *events.Message) (*waE2E.ReactionMessage, error)
	// calls is held for reading by what uses the archive, so that closing waits for it.
	calls sync.RWMutex
	close func() error
}

func openCapture(dir string, log *logrus.Entry) (*capture, error) {
	store, err := archive.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open archive in %s: %w", dir, err)
	}

	history, err := newHistoryWorker(dir, store, log)
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}

	media := newMediaWorker(store, log)
	names := newNameWorker(store, log)
	history.indexed = names.indexed
	backfill := newBackfillWorker(store, log)
	history.answered = backfill.answered

	c := &capture{archive: store, history: history, media: media, names: names, backfill: backfill, log: log} //nolint:exhaustruct_v5
	c.close = sync.OnceValue(func() error {
		backfill.stop() // first, as history waits for the request it is sending
		history.stop()
		media.stop()
		names.stop()

		c.calls.Lock()
		defer c.calls.Unlock()

		return store.Close()
	})

	return c, nil
}

// requestFullHistory asks the phone, while pairing, for all the history it has.
// WhatsApp gives its desktop app more of it than a browser.
func requestFullHistory(props *waCompanionReg.DeviceProps) {
	props.RequireFullSync = new(true)
	props.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()

	if props.GetHistorySyncConfig() == nil {
		props.HistorySyncConfig = new(waCompanionReg.DeviceProps_HistorySyncConfig)
	}

	props.HistorySyncConfig.FullSyncDaysLimit = new(uint32(fullSyncDays))
	props.HistorySyncConfig.FullSyncSizeMbLimit = new(uint32(fullSyncSizeMB))
}

// announcedHistory returns the notification of a history chunk in message, or
// nil. Only the own phone announces history; anyone else could forge it.
func announcedHistory(message *events.Message) *waE2E.HistorySyncNotification {
	if !message.Info.IsFromMe {
		return nil
	}

	return message.Message.GetProtocolMessage().GetHistorySyncNotification()
}

// live archives a received message, or queues the history chunk it announces.
// It returns false only when WhatsApp must deliver the message again, which is
// when a notification was not saved: any other message would be relayed twice.
func (c *capture) live(message *events.Message) bool {
	if c == nil {
		return true
	}

	c.calls.RLock()
	defer c.calls.RUnlock()

	ctx := context.Background()
	info := message.Info

	if notification := announcedHistory(message); notification != nil {
		err := c.history.enqueue(info, notification)
		if err != nil {
			c.log.Errorf("Failed to save history notification %s: %v", info.ID, err)
			return false
		}

		err = c.received(ctx, info.ID)
		if err != nil {
			c.log.Warnf("Failed to confirm history notification %s: %v", info.ID, err)
		}

		return true
	}

	err := c.store(ctx, message)
	if err != nil {
		c.log.Errorf("Failed to archive message %s in %s: %v", info.ID, info.Chat, err)
	}

	return true
}

// readable returns message, or a copy with the plain edit or reaction that its
// encrypted one holds. One that can not be read is logged and stays as it came.
func (c *capture) readable(ctx context.Context, message *events.Message) *events.Message {
	content, _ := unwrap(message.RawMessage)

	var (
		opened *waE2E.Message
		err    error
	)

	switch {
	case content.GetEncReactionMessage() != nil:
		opened, err = c.openReaction(ctx, message, content)
	case isSecretEdit(content.GetSecretEncryptedMessage()):
		opened, err = c.openEdit(ctx, message, content)
	default:
		return message
	}

	if err != nil {
		c.log.Errorf("Failed to decrypt message %s in %s: %v", message.Info.ID, message.Info.Chat, err)
		return message
	}

	plain := *message
	plain.RawMessage = opened

	return &plain
}

// openReaction returns the plain reaction of an encrypted one, which is the
// unwrapped content of message. Its target is only outside of the encryption.
func (c *capture) openReaction(ctx context.Context, message *events.Message, content *waE2E.Message) (*waE2E.Message, error) {
	if c.decryptReaction == nil {
		return nil, errNoDecryption
	}

	if len(content.GetEncReactionMessage().GetEncIV()) != secretNonceSize {
		return nil, errSecretNonce
	}

	request := *message
	request.Message = content

	reaction, err := c.decryptReaction(ctx, &request)
	if err != nil {
		return nil, err
	}

	target := content.GetEncReactionMessage().GetTargetMessageKey()
	if target.GetID() == "" {
		return nil, errReactionWithoutTarget
	}

	reaction.Key = target

	return &waE2E.Message{ReactionMessage: reaction}, nil //nolint:exhaustruct_v5
}

// openEdit returns the plain edit of an encrypted one, which is the unwrapped
// content of message.
func (c *capture) openEdit(ctx context.Context, message *events.Message, content *waE2E.Message) (*waE2E.Message, error) {
	edit, err := c.decryptEdit(ctx, message, content)
	if err != nil {
		return nil, err
	}

	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{ //nolint:exhaustruct_v5
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: content.GetSecretEncryptedMessage().GetTargetMessageKey(), EditedMessage: edit,
	}}, nil
}

// decryptEdit returns the new content of the target of an encrypted edit, which
// is the unwrapped content of message.
func (c *capture) decryptEdit(ctx context.Context, message *events.Message, content *waE2E.Message) (*waE2E.Message, error) {
	if c.decrypt == nil {
		return nil, errNoDecryption
	}

	if len(content.GetSecretEncryptedMessage().GetEncIV()) != secretNonceSize {
		return nil, errSecretNonce
	}

	request := *message
	request.Message = content

	decrypted, err := c.decrypt(ctx, &request)
	if err != nil {
		return nil, err
	}

	return secretEditContent(content.GetSecretEncryptedMessage(), decrypted)
}

func (c *capture) store(ctx context.Context, message *events.Message) error {
	batch, err := archiveChange(c.readable(ctx, message), archive.SourceLive)
	if err != nil {
		return err
	}

	if len(batch.Messages)+len(batch.Edits)+len(batch.Deletes) == 0 {
		return nil
	}

	info := message.Info

	// The message is stored even when its addresses or chat are not.
	linkErr := linkAddresses(ctx, c.archive, info.Sender, info.SenderAlt)
	if info.IsFromMe && !info.IsGroup {
		linkErr = errors.Join(linkErr, linkAddresses(ctx, c.archive, info.Chat, info.RecipientAlt))
	}

	err = errors.Join(
		linkErr,
		c.archive.UpsertChat(ctx, info.Chat.ToNonAD().String(), "", chatKind(info.Chat)),
		c.archive.Store(ctx, batch),
	)

	c.media.notify()

	if chatKind(info.Chat) == archive.ChatDirect {
		c.names.chat(info.Chat.ToNonAD())
	}

	return err
}

// sent archives a message the bridge sent as own, which WhatsApp does not echo.
func (c *capture) sent(own, chat types.JID, id types.MessageID, at time.Time, message *waE2E.Message) {
	if c == nil {
		return
	}

	evt := new(events.Message)
	evt.RawMessage = message
	evt.Info.Chat, evt.Info.Sender, evt.Info.IsFromMe = chat, own, true
	evt.Info.IsGroup = chat.Server == types.GroupServer
	evt.Info.ID, evt.Info.Timestamp = id, at

	c.live(evt.UnwrapRaw())
}

// linkAddresses records that a phone JID and a LID, in any order, are the same person.
func linkAddresses(ctx context.Context, store *archive.Archive, first, second types.JID) error {
	if first.Server == types.DefaultUserServer {
		first, second = second, first
	}

	if first.Server != types.HiddenUserServer || second.Server != types.DefaultUserServer {
		return nil
	}

	return store.UpsertPerson(ctx, archive.Person{ //nolint:exhaustruct_v5
		JID: first.ToNonAD().String(), Person: second.ToNonAD().String(),
	})
}

func chatKind(chat types.JID) archive.ChatKind {
	switch {
	case chat.Server == types.GroupServer:
		return archive.ChatGroup
	case isDirectJid(chat.String()):
		return archive.ChatDirect
	default:
		return archive.ChatOther
	}
}

// openArchive opens the archive when one is configured. Without it a paired
// device still relays, while an unpaired one would lose the history of pairing.
func (b *Bwhatsapp) openArchive(paired bool) error {
	b.capture = nil // a reconnection must not use the closed one

	dir := b.GetString(cfgArchiveDir)
	if dir == "" {
		return nil
	}

	opened, err := openCapture(dir, b.Log)
	if err != nil && paired {
		b.Log.Errorf("Relaying without archiving any message: %v", err)
		return nil
	}

	if err != nil {
		return err
	}

	if pause := b.GetInt(cfgMediaPauseMS); pause > 0 {
		opened.media.pause = time.Duration(pause) * time.Millisecond
	}

	if limit := b.GetInt(cfgMediaMaxMB); limit > 0 {
		opened.media.maxMB = int64(limit)
	}

	opened.backfill.perHour = b.GetInt(cfgBackfillPerHour)
	b.capture = opened

	return nil
}

// captureEvents makes WhatsApp keep each message until its handler returned,
// deliver one that failed again, and leave the history to the archive. A
// configured archive that did not open counts too, so that no history is
// confirmed that nobody saved.
func (b *Bwhatsapp) captureEvents() {
	if b.GetString(cfgArchiveDir) == "" {
		return
	}

	client := b.wc
	client.ManualHistorySyncDownload = true
	client.DisableManualHistorySyncReceipt = true
	client.SynchronousAck = true
	client.EnableDecryptedEventBuffer = true

	if b.capture != nil {
		b.capture.received = func(ctx context.Context, id types.MessageID) error {
			return client.SendProtocolMessageReceipt(ctx, id, types.ReceiptTypeHistorySync)
		}
		b.capture.decrypt = client.DecryptSecretEncryptedMessage
		b.capture.decryptReaction = client.DecryptReaction
		// A device has no stores until it is paired, so they are looked up on use.
		b.capture.names.source = nameSource{
			contacts: func(ctx context.Context) (map[types.JID]types.ContactInfo, error) {
				return client.Store.Contacts.GetAllContacts(ctx)
			},
			phone: func(ctx context.Context, lid types.JID) (types.JID, error) {
				return client.Store.LIDs.GetPNForLID(ctx, lid)
			},
		}
	}
}

// startNames gives the archived chats and people their names, which follow the
// events from then on.
func (b *Bwhatsapp) startNames() {
	if b.capture == nil {
		return
	}

	for _, group := range b.joinedGroups {
		b.capture.names.group(group.JID, group.GroupName)
	}

	b.capture.names.start()
}

// startHistory begins to download the announced history, and the files of the
// work chats, over the connection, and to ask for older history if configured.
func (b *Bwhatsapp) startHistory() {
	if b.capture == nil {
		return
	}

	client := b.wc
	own := historyOwner{ID: client.Store.GetJID().ToNonAD(), LID: client.Store.GetLID().ToNonAD()}

	err := linkAddresses(context.Background(), b.capture.archive, own.ID, own.LID)
	if err != nil {
		b.Log.Errorf("Failed to archive own addresses: %v", err)
	}

	b.capture.history.start(historySource{
		own: own,
		download: func(ctx context.Context, notification *waE2E.HistorySyncNotification) (*historySync, error) {
			return client.DownloadHistorySync(ctx, notification, true)
		},
		remove: func(ctx context.Context, notification *waE2E.HistorySyncNotification) error {
			return client.DeleteMedia(ctx, whatsmeow.MediaHistory, notification.GetDirectPath(),
				notification.GetFileEncSHA256(), notification.GetEncHandle())
		},
		reupload: func(ctx context.Context, id types.MessageID, notification *waE2E.HistorySyncNotification) error {
			return client.SendHistorySyncServerErrorReceipt(ctx, id, notification.GetMediaKey())
		},
	})

	connected := func() bool { return client.IsConnected() && client.IsLoggedIn() }

	b.capture.media.start(mediaSource{connected: connected, download: client.Download})
	b.capture.backfill.start(backfillSource{
		connected: connected,
		request: func(ctx context.Context, oldest *types.MessageInfo) (types.MessageID, error) {
			resp, err := client.SendPeerMessage(ctx, client.BuildHistorySyncRequest(oldest, backfillCount))
			return resp.ID, err
		},
	})
}

// send sends message to chat and archives it once WhatsApp accepted it.
func (b *Bwhatsapp) send(chat types.JID, message *waE2E.Message, id types.MessageID) error {
	resp, err := b.wc.SendMessage(context.Background(), chat, message, whatsmeow.SendRequestExtra{ID: id})
	b.capture.outcome(b.wc.Store.GetJID(), chat, id, resp.Timestamp, message, err)

	return err
}

// outcome archives a message unless WhatsApp refused it. One whose answer
// timed out left the bridge, and nothing else would tell that it exists.
func (c *capture) outcome(own, chat types.JID, id types.MessageID, at time.Time, message *waE2E.Message, err error) {
	switch {
	case err == nil:
		c.sent(own, chat, id, at, message)
	case errors.Is(err, whatsmeow.ErrMessageTimedOut):
		c.sent(own, chat, id, time.Now(), message)
	}
}
