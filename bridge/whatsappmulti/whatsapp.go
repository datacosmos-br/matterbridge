package bwhatsapp

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/mdp/qrterminal"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"

	_ "modernc.org/sqlite" // needed for sqlite
)

const (
	// Account config parameters
	cfgNumber = "Number"
	// cfgInventoryFile stores the durable chat inventory (JSON) when set.
	cfgInventoryFile = "InventoryFile"
	// cfgArchiveDir keeps every message and the history in this directory when set.
	cfgArchiveDir = "ArchiveDir"
	// cfgMediaPauseMS is the pause between two downloads of archived files.
	cfgMediaPauseMS = "MediaPauseMS"
	// cfgMediaMaxMB is the size over which a file is not archived.
	cfgMediaMaxMB = "MediaMaxMB"
	// cfgFullHistorySync asks for the whole history when pairing.
	cfgFullHistorySync = "FullHistorySync"
	// cfgBackfillPerHour is how many requests for older history the phone gets in an hour.
	cfgBackfillPerHour = "BackfillPerHour"
	// cfgPairPhone pairs with an 8-digit code typed on the phone instead of a QR code.
	cfgPairPhone = "PairPhone"
)

// Errors returned while pairing WhatsApp.
var (
	errNotPairedAfterQR = errors.New("failed to pair WhatsApp: no device was paired before the deadline")
	errQRChannel        = errors.New("failed to get QR channel")
	errConnectWhatsApp  = errors.New("failed to connect to WhatsApp")
	errMissingNumber    = errors.New("whatsapp's telephone number need to be configured")
)

// Bwhatsapp Bridge structure keeping all the information needed for relying
type Bwhatsapp struct {
	*bridge.Config

	startedAt    time.Time
	wc           *whatsmeow.Client
	contacts     map[types.JID]types.ContactInfo
	users        map[string]types.ContactInfo
	joinedGroups []*types.GroupInfo
	reactions    *lru.Cache[string, string]
	botReactions *helper.SingleReaction
	capture      *capture
	// avatars holds the photo of each sender asked for, also when there is none.
	avatars *lru.Cache[types.JID, string]
	picture func(ctx context.Context, jid types.JID) (string, error)
}

type Replyable struct {
	MessageID types.MessageID
	Sender    types.JID
}

// New Create a new WhatsApp bridge. This will be called for each [whatsapp.<server>] entry you have in the config file
func New(cfg *bridge.Config) bridge.Bridger {
	number := cfg.GetString(cfgNumber)

	if number == "" {
		cfg.Log.Fatalf("Missing configuration for WhatsApp bridge: Number")
	}

	b := &Bwhatsapp{
		Config: cfg,

		users:        make(map[string]types.ContactInfo),
		botReactions: helper.NewSingleReaction(5000),
	}
	b.picture = b.profilePicture

	b.reactions, _ = lru.New[string, string](5000)
	b.avatars, _ = lru.New[types.JID, string](5000)

	return b
}

// Connect to WhatsApp. Required implementation of the Bridger interface
func (b *Bwhatsapp) Connect() error {
	device, err := b.getDevice()
	if err != nil {
		return err
	}

	err = b.openArchive(device.ID != nil)
	if err != nil {
		return err
	}

	err = b.connect(device)
	if err != nil {
		// A failed connection must not keep the archive open for the next one.
		return errors.Join(err, b.Disconnect())
	}

	return nil
}

// Disconnect is called while reconnecting to the bridge
// Required implementation of the Bridger interface
func (b *Bwhatsapp) Disconnect() error {
	if b.wc != nil {
		b.wc.Disconnect()
	}

	if b.capture == nil {
		return nil
	}

	return b.capture.close()
}

// JoinChannel Join a WhatsApp group specified in gateway config as channel='number-id@g.us' or channel='Channel name'
// Required implementation of the Bridger interface
// https://github.com/42wim/matterbridge/blob/2cfd880cdb0df29771bf8f31df8d990ab897889d/bridge/bridge.go#L11-L16
func (b *Bwhatsapp) JoinChannel(channel config.ChannelInfo) error {
	byJid := isGroupJid(channel.Name)

	// A direct chat (self, user or device JID) has nothing to join: WhatsApp
	// routes messages to it once the session is connected.
	if isDirectJid(channel.Name) {
		return nil
	}

	// verify if we are member of the given group
	if byJid {
		gJID, err := types.ParseJID(channel.Name)
		if err != nil {
			return err
		}

		for _, group := range b.joinedGroups {
			if group.JID == gJID {
				return nil
			}
		}
	}

	foundGroups := []string{}

	for _, group := range b.joinedGroups {
		if group.Name == channel.Name {
			foundGroups = append(foundGroups, group.Name)
		}
	}

	switch len(foundGroups) {
	case 0:
		// didn't match any group - print out possibilites
		for _, group := range b.joinedGroups {
			b.Log.Infof("%s %s", group.JID, group.Name)
		}
		return fmt.Errorf("please specify group's JID from the list above instead of the name '%s'", channel.Name)
	case 1:
		return fmt.Errorf("group name might change. Please configure gateway with channel=\"%v\" instead of channel=\"%v\"", foundGroups[0], channel.Name)
	default:
		return fmt.Errorf("there is more than one group with name '%s'. Please specify one of JIDs as channel name: %v", channel.Name, foundGroups)
	}
}

// Post a document message from the bridge to WhatsApp
func (b *Bwhatsapp) PostDocumentMessage(msg config.Message, filetype string) (string, error) {
	groupJID, _ := types.ParseJID(msg.Channel)

	fi := msg.Extra["file"][0].(config.FileInfo)

	caption := msg.Username + fi.Comment

	resp, err := b.wc.Upload(context.Background(), *fi.Data, whatsmeow.MediaDocument)
	if err != nil {
		return "", err
	}

	// Post document message
	var message waE2E.Message

	var ctx *waE2E.ContextInfo
	if msg.ParentID != "" {
		ctx, _ = b.getNewReplyContext(msg.ParentID)
	}

	message.DocumentMessage = &waE2E.DocumentMessage{
		Title:         &fi.Name,
		FileName:      &fi.Name,
		Mimetype:      &filetype,
		Caption:       &caption,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    new(resp.FileLength),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		ContextInfo:   ctx,
	}

	b.Log.Debugf("=> Sending %#v as a document", msg)

	ID := whatsmeow.GenerateMessageID()
	err = b.send(groupJID, &message, ID)

	return ID, err
}

// Post an image message from the bridge to WhatsApp
// Handle, for sure image/jpeg, image/png and image/gif MIME types
func (b *Bwhatsapp) PostImageMessage(msg config.Message, filetype string) (string, error) {
	fi := msg.Extra["file"][0].(config.FileInfo)

	caption := msg.Username + fi.Comment

	resp, err := b.wc.Upload(context.Background(), *fi.Data, whatsmeow.MediaImage)
	if err != nil {
		return "", err
	}

	var message waE2E.Message

	var ctx *waE2E.ContextInfo
	if msg.ParentID != "" {
		ctx, _ = b.getNewReplyContext(msg.ParentID)
	}

	message.ImageMessage = &waE2E.ImageMessage{
		Mimetype:      &filetype,
		Caption:       &caption,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    new(resp.FileLength),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		ContextInfo:   ctx,
	}

	b.Log.Debugf("=> Sending %#v as an image", msg)

	return b.sendMessage(msg, &message)
}

// Post a video message from the bridge to WhatsApp
func (b *Bwhatsapp) PostVideoMessage(msg config.Message, filetype string) (string, error) {
	fi := msg.Extra["file"][0].(config.FileInfo)

	caption := msg.Username + fi.Comment

	resp, err := b.wc.Upload(context.Background(), *fi.Data, whatsmeow.MediaVideo)
	if err != nil {
		return "", err
	}

	var message waE2E.Message

	var ctx *waE2E.ContextInfo
	if msg.ParentID != "" {
		ctx, _ = b.getNewReplyContext(msg.ParentID)
	}

	message.VideoMessage = &waE2E.VideoMessage{
		Mimetype:      &filetype,
		Caption:       &caption,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    new(resp.FileLength),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		ContextInfo:   ctx,
	}

	b.Log.Debugf("=> Sending %#v as a video", msg)

	return b.sendMessage(msg, &message)
}

// Post audio inline
func (b *Bwhatsapp) PostAudioMessage(msg config.Message, filetype string) (string, error) {
	groupJID, _ := types.ParseJID(msg.Channel)

	fi := msg.Extra["file"][0].(config.FileInfo)

	resp, err := b.wc.Upload(context.Background(), *fi.Data, whatsmeow.MediaAudio)
	if err != nil {
		return "", err
	}

	var message waE2E.Message

	var ctx *waE2E.ContextInfo
	if msg.ParentID != "" {
		ctx, _ = b.getNewReplyContext(msg.ParentID)
	}

	message.AudioMessage = &waE2E.AudioMessage{
		Mimetype:      &filetype,
		MediaKey:      resp.MediaKey,
		FileEncSHA256: resp.FileEncSHA256,
		FileSHA256:    resp.FileSHA256,
		FileLength:    new(resp.FileLength),
		URL:           &resp.URL,
		DirectPath:    &resp.DirectPath,
		ContextInfo:   ctx,
	}

	b.Log.Debugf("=> Sending %#v as audio", msg)

	ID, err := b.sendMessage(msg, &message)

	var captionMessage waE2E.Message
	caption := msg.Username + fi.Comment + "\u2B06" // the char on the end is upwards arrow emoji
	captionMessage.Conversation = &caption

	captionID := whatsmeow.GenerateMessageID()
	err = b.send(groupJID, &captionMessage, captionID)

	return ID, err
}

// Send a message from the bridge to WhatsApp
func (b *Bwhatsapp) Send(msg config.Message) (string, error) {
	groupJID, _ := types.ParseJID(msg.Channel)

	if msg.IsReaction() {
		target, err := b.parseMessageID(msg.ID)
		if err != nil {
			return "", err
		}

		return "", b.sendReaction(&msg, target)
	}

	extendedMsgID, _ := b.parseMessageID(msg.ID)
	msg.ID = extendedMsgID.MessageID

	b.Log.Debugf("=> Receiving %#v", msg)

	// Edit message: ID is the target and Text the new content.
	if msg.Event == config.EventMsgEdit {
		return b.sendEdit(groupJID, msg.ID, msg.Text)
	}

	// Delete message
	if msg.Event == config.EventMsgDelete {
		if msg.ID == "" {
			// No message ID in case action is executed on a message sent before the bridge was started
			// and then the bridge cache doesn't have this message ID mapped
			return "", nil
		}

		revoke := b.wc.BuildRevoke(groupJID, types.EmptyJID, msg.ID)

		return "", b.send(groupJID, revoke, b.wc.GenerateMessageID())
	}

	// Handle Upload a file
	if len(msg.Extra["file"]) > 0 {
		fi := msg.Extra["file"][0].(config.FileInfo)
		filetype := mime.TypeByExtension(filepath.Ext(fi.Name))

		b.Log.Debugf("Extra file is %#v", filetype)

		// TODO: add different types
		// TODO: add webp conversion
		switch filetype {
		case "image/jpeg", "image/png", "image/gif":
			return b.PostImageMessage(msg, filetype)
		case "video/mp4", "video/3gpp": // TODO: Check if codecs are supported by WA
			return b.PostVideoMessage(msg, filetype)
		case "audio/ogg":
			return b.PostAudioMessage(msg, "audio/ogg; codecs=opus") // TODO: Detect if it is actually OPUS
		case "audio/aac", "audio/mp4", "audio/amr", "audio/mpeg":
			return b.PostAudioMessage(msg, filetype)
		default:
			return b.PostDocumentMessage(msg, filetype)
		}
	}

	var message waE2E.Message
	text := msg.Username + msg.Text

	// If we have a parent ID send an extended message
	if msg.ParentID != "" {
		replyContext, err := b.getNewReplyContext(msg.ParentID)

		if err == nil {
			message = waE2E.Message{
				ExtendedTextMessage: &waE2E.ExtendedTextMessage{
					Text:        &text,
					ContextInfo: replyContext,
				},
			}

			return b.sendMessage(msg, &message)
		}
	}

	message.Conversation = &text

	return b.sendMessage(msg, &message)
}

func (b *Bwhatsapp) connect(device *store.Device) error {
	number := b.GetString(cfgNumber)
	if number == "" {
		return errMissingNumber
	}

	b.Log.Debugln("Connecting to WhatsApp..")

	b.wc = whatsmeow.NewClient(device, waLog.Stdout("Client", "INFO", true))
	b.captureEvents()
	b.wc.AddEventHandlerWithSuccessStatus(b.eventHandler)

	err := b.logIn()
	if err != nil {
		return err
	}

	b.Log.Infoln("WhatsApp connection successful")
	b.startHistory()

	b.contacts, err = b.wc.Store.Contacts.GetAllContacts(context.Background())
	if err != nil {
		return fmt.Errorf("failed to get contacts: %w", err)
	}

	b.joinedGroups, err = b.wc.GetJoinedGroups(context.Background())
	if err != nil {
		return fmt.Errorf("failed to get list of joined groups: %w", err)
	}

	b.startNames()

	if path := b.GetString(cfgInventoryFile); path != "" {
		inventory, err := writeInventory(path, b.joinedGroups, b.contacts)
		if err != nil {
			return fmt.Errorf("write inventory: %w", err)
		}

		b.Log.Infof("Wrote inventory of %d groups and %d people to %s", len(inventory.Groups), len(inventory.People), path)
	}

	b.startedAt = time.Now()

	// map all the users
	for id, contact := range b.contacts {
		if !isGroupJid(id.String()) && id.String() != "status@broadcast" {
			// it is user
			b.users[id.String()] = contact
		}
	}

	return nil
}

// logIn connects to WhatsApp, pairing the device first when it is new.
func (b *Bwhatsapp) logIn() error {
	firstlogin := false

	var err error

	if b.wc.Store.ID == nil {
		firstlogin = true

		if b.GetBool(cfgFullHistorySync) {
			requestFullHistory(store.DeviceProps)
		}

		err = b.pairDevice()
		if err != nil {
			return err
		}
	} else {
		err = b.wc.Connect()
		if err != nil {
			return fmt.Errorf("%w: %w", errConnectWhatsApp, err)
		}
	}

	// disconnect and reconnect on our first login/pairing
	// for some reason the GetJoinedGroups in JoinChannel doesn't work on first login
	if firstlogin {
		b.wc.Disconnect()
		time.Sleep(time.Second)

		err = b.wc.Connect()
		if err != nil {
			return fmt.Errorf("%w: %w", errConnectWhatsApp, err)
		}
	}

	return nil
}

func (b *Bwhatsapp) sendMessage(rmsg config.Message, message *waE2E.Message) (string, error) {
	groupJID, _ := types.ParseJID(rmsg.Channel)
	ID := whatsmeow.GenerateMessageID()

	err := b.send(groupJID, message, ID)

	return getMessageIdFormat(*b.wc.Store.ID, ID), err
}

// requirePairedAfterQR refuses to continue when the QR flow ended without a
// paired device. After a timeout the store has no ID, and both the reconnect
// and the contact/group queries would dereference the nil device.
func (b *Bwhatsapp) requirePairedAfterQR() error {
	if b.wc.Store.ID == nil {
		return errNotPairedAfterQR
	}

	return nil
}

// pairDevice requests one pairing flow and waits for its outcome. It never
// cycles: WhatsApp throttles code requests per number (429 rate-overlimit) and
// expects one code per socket, so a new attempt is a new explicit start.
func (b *Bwhatsapp) pairDevice() error {
	qrChan, err := b.wc.GetQRChannel(context.Background())
	if err != nil && !errors.Is(err, whatsmeow.ErrQRStoreContainsID) {
		return fmt.Errorf("%w: %w", errQRChannel, err)
	}

	err = b.wc.Connect()
	if err != nil {
		return fmt.Errorf("%w: %w", errConnectWhatsApp, err)
	}

	if b.GetBool(cfgPairPhone) {
		err = b.pairWithPhone(qrChan)
		if err != nil {
			return err
		}
	} else {
		b.showQR(qrChan)
	}

	return b.requirePairedAfterQR()
}

// showQR prints the rotating QR codes until the channel closes.
func (b *Bwhatsapp) showQR(qrChan <-chan whatsmeow.QRChannelItem) {
	if qrChan == nil {
		return
	}

	for evt := range qrChan {
		if evt.Event == "code" {
			qrterminal.GenerateHalfBlock(evt.Code, qrterminal.L, os.Stdout)
		} else {
			b.Log.Infof("QR channel result: %s", evt.Event)
		}
	}
}

// pairWithPhone shows the pairing code for the current websocket and waits
// until the device is paired or the socket closes (~160s).
func (b *Bwhatsapp) pairWithPhone(qrChan <-chan whatsmeow.QRChannelItem) error {
	// whatsmeow requires the websocket to be established; the first QR item
	// proves it. The QR codes that keep arriving are drained and not shown.
	waitForQR(qrChan, 20*time.Second)

	if qrChan != nil {
		go func() {
			for range qrChan {
			}
		}()
	}

	code, err := b.wc.PairPhone(context.Background(), b.GetString(cfgNumber), true, whatsmeow.PairClientChrome, "Chrome (Linux)")
	if err != nil {
		return fmt.Errorf("failed to get pairing code: %w", err)
	}

	b.Log.Infof("Pairing code: %s - enter it on the phone: WhatsApp > Linked devices > Link with phone number", code)

	for b.wc.Store.ID == nil && b.wc.IsConnected() {
		time.Sleep(time.Second)
	}

	return nil
}

// waitForQR consumes the first QR item, which proves the pairing websocket is
// ready. A nil or closed channel returns false instead of blocking forever.
func waitForQR(qrChan <-chan whatsmeow.QRChannelItem, timeout time.Duration) bool {
	if qrChan == nil {
		return false
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case _, ok := <-qrChan:
		return ok
	case <-timer.C:
		return false
	}
}
