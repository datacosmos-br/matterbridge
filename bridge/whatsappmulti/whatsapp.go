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
	"go.mau.fi/whatsmeow/types/events"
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

const (
	// firstCodeTimeout is how long WhatsApp may take to accept a new connection.
	firstCodeTimeout = time.Minute
	// pairingTimeout is a limit for a pairing whose outcome is never reported:
	// WhatsApp itself ends one that nobody completes in about 160 seconds.
	pairingTimeout = 5 * time.Minute
	// loginTimeout is how long the login that follows a pairing may take. The
	// first one uploads the encryption keys, which is slow on a loaded machine.
	loginTimeout = 5 * time.Minute
)

// Errors returned while pairing WhatsApp.
var (
	errNotPaired           = errors.New("failed to pair WhatsApp")
	errNoFirstCode         = errors.New("WhatsApp did not offer a pairing")
	errPairingTimeout      = errors.New("no outcome was reported before the deadline")
	errLoginRefused        = errors.New("WhatsApp refused the login")
	errNoLoginAfterPairing = errors.New("WhatsApp was paired but did not log in before the deadline: start again with the same SessionFile, without pairing")
	errQRChannel           = errors.New("failed to get QR channel")
	errConnectWhatsApp     = errors.New("failed to connect to WhatsApp")
	errMissingNumber       = errors.New("whatsapp's telephone number need to be configured")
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
	if b.wc.Store.ID == nil {
		if b.GetBool(cfgFullHistorySync) {
			requestFullHistory(store.DeviceProps)
		}

		return b.pairDevice()
	}

	err := b.wc.Connect()
	if err != nil {
		return fmt.Errorf("%w: %w", errConnectWhatsApp, err)
	}

	return nil
}

func (b *Bwhatsapp) sendMessage(rmsg config.Message, message *waE2E.Message) (string, error) {
	groupJID, _ := types.ParseJID(rmsg.Channel)
	ID := whatsmeow.GenerateMessageID()

	err := b.send(groupJID, message, ID)

	return getMessageIdFormat(*b.wc.Store.ID, ID), err
}

// pairDevice requests one pairing flow and waits for its outcome. It never
// cycles: WhatsApp throttles code requests per number (429 rate-overlimit) and
// expects one code per socket, so a new attempt is a new explicit start.
//
// It never closes the connection either. whatsmeow stores the device ID before
// it sends the pairing confirmation, and the server then asks it to reconnect,
// so a disconnect from here can cut the confirmation and void the pairing.
func (b *Bwhatsapp) pairDevice() error {
	// The handler comes before the one of the pairing channel, so the reason of
	// a refusal is known when that channel closes. It also stays registered:
	// removing it waits for the handlers that are running, and one that relays a
	// message waits for the router, which only starts reading once this bridge
	// has connected.
	login := make(chan error, 1)
	b.wc.AddEventHandler(b.pairingEvents(login))

	qrChan, err := b.wc.GetQRChannel(context.Background())
	if err != nil {
		return fmt.Errorf("%w: %w", errQRChannel, err)
	}

	err = b.wc.Connect()
	if err != nil {
		return fmt.Errorf("%w: %w", errConnectWhatsApp, err)
	}

	if b.GetBool(cfgPairPhone) {
		err = b.showPairingCode(qrChan)
		if err != nil {
			return withRefusal(err, login)
		}
	}

	return b.finishPairing(qrChan, login)
}

// showPairingCode shows the code to type on the phone for the current websocket.
func (b *Bwhatsapp) showPairingCode(qrChan <-chan whatsmeow.QRChannelItem) error {
	// whatsmeow requires the websocket to be established; the first QR item
	// proves it. Code requests are throttled, so none is made before that.
	err := b.awaitFirstCode(qrChan, firstCodeTimeout)
	if err != nil {
		return err
	}

	code, err := b.wc.PairPhone(context.Background(), b.GetString(cfgNumber), true, whatsmeow.PairClientChrome, "Chrome (Linux)")
	if err != nil {
		return fmt.Errorf("failed to get pairing code: %w", err)
	}

	b.Log.Infof("Pairing code: %s - enter it on the phone within 2 minutes: WhatsApp > Linked devices > Link with phone number", code)

	return nil
}

// finishPairing waits until the device is paired and logged in.
func (b *Bwhatsapp) finishPairing(qrChan <-chan whatsmeow.QRChannelItem, login <-chan error) error {
	err := b.awaitPairing(qrChan, pairingTimeout)
	if err != nil {
		return withRefusal(err, login)
	}

	return awaitLogin(login, loginTimeout)
}

// withRefusal adds to err the reason why WhatsApp refused the connection, if it did.
func withRefusal(err error, login <-chan error) error {
	select {
	case refusal := <-login:
		return errors.Join(err, refusal)
	default:
		return err
	}
}

// awaitPairing waits for whatsmeow to report the outcome of the pairing, which
// it does after the confirmation was sent, and prints the rotating QR codes
// meanwhile unless a pairing code is in use.
func (b *Bwhatsapp) awaitPairing(qrChan <-chan whatsmeow.QRChannelItem, timeout time.Duration) error {
	var (
		last     whatsmeow.QRChannelItem
		cause    error
		deadline = time.After(timeout)
	)

	for {
		select {
		case item, open := <-qrChan:
			if !open {
				return pairingOutcome(last, cause)
			}

			last = item
			if item.Error != nil {
				cause = item.Error
			}

			b.showPairingItem(item)
		case <-deadline:
			return pairingOutcome(last, errors.Join(errPairingTimeout, cause))
		}
	}
}

// pairingOutcome turns the last item of the pairing channel, and the last error
// seen on it, into the result of the pairing.
func pairingOutcome(last whatsmeow.QRChannelItem, cause error) error {
	switch {
	case last.Event == whatsmeow.QRChannelSuccess.Event:
		return nil
	case cause != nil:
		return fmt.Errorf("%w: %s: %w", errNotPaired, last.Event, cause)
	default:
		return fmt.Errorf("%w: %s", errNotPaired, last.Event)
	}
}

// showPairingItem tells the operator what happened in the pairing.
func (b *Bwhatsapp) showPairingItem(item whatsmeow.QRChannelItem) {
	switch {
	case item.Event == whatsmeow.QRChannelEventCode:
		if !b.GetBool(cfgPairPhone) {
			qrterminal.GenerateHalfBlock(item.Code, qrterminal.L, os.Stdout)
		}
	case item.Error != nil:
		b.Log.Errorf("Pairing: %s: %v", item.Event, item.Error)
	case item.Event == whatsmeow.QRChannelEventPasskeyRequest:
		b.Log.Error("Pairing: WhatsApp asked for a passkey, which this bridge does not support")
	default:
		b.Log.Infof("Pairing: %s", item.Event)
	}
}

// pairingEvents returns an event handler that reports on login the outcome of
// the first login: nil, or the reason why WhatsApp refused it.
func (b *Bwhatsapp) pairingEvents(login chan<- error) whatsmeow.EventHandler {
	return func(evt any) {
		var outcome error

		switch evt := evt.(type) {
		case *events.Connected:
		case *events.PairCodeRefresh:
			b.Log.Error("Pairing: the phone asked for a new code, so the one shown is no longer valid: stop and start again")

			return
		case *events.LoggedOut:
			outcome = fmt.Errorf("%w: logged out, pair again with a new SessionFile: %s", errLoginRefused, evt.Reason)
		case *events.TemporaryBan:
			outcome = fmt.Errorf("%w: %s", errLoginRefused, evt)
		case *events.ConnectFailure:
			outcome = fmt.Errorf("%w: %s: %s", errLoginRefused, evt.Reason, evt.Message)
		case *events.ClientOutdated:
			outcome = fmt.Errorf("%w: this version of the client is outdated", errLoginRefused)
		case *events.StreamReplaced:
			outcome = fmt.Errorf("%w: another process uses the same session", errLoginRefused)
		default:
			return
		}

		select {
		case login <- outcome:
		default:
		}
	}
}

// awaitLogin waits for the reconnection whatsmeow makes by itself after a
// pairing. Groups can only be listed once it is done.
func awaitLogin(login <-chan error, timeout time.Duration) error {
	select {
	case err := <-login:
		return err
	case <-time.After(timeout):
		return errNoLoginAfterPairing
	}
}

// awaitFirstCode consumes the first item of the pairing channel, which proves
// that the pairing websocket is ready unless it is already the final outcome.
func (b *Bwhatsapp) awaitFirstCode(qrChan <-chan whatsmeow.QRChannelItem, timeout time.Duration) error {
	select {
	case item := <-qrChan:
		if item.Event == whatsmeow.QRChannelEventCode {
			return nil
		}

		b.showPairingItem(item)

		return fmt.Errorf("%w: %s: %w", errNotPaired, item.Event, errors.Join(errNoFirstCode, item.Error))
	case <-time.After(timeout):
		return fmt.Errorf("%w: %w", errNotPaired, errNoFirstCode)
	}
}
