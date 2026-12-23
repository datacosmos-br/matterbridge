package bwhatsapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
)

var (
	errReactionWithoutMessage = errors.New("reaction does not reference a message")
	errReactionWithoutAuthor  = errors.New("group reaction does not name the reacted message author")
	errRevokeWithoutTarget    = errors.New("revoke has no target message ID")
	errRevokeAuthor           = errors.New("revoke names an invalid author")
)

func (b *Bwhatsapp) reloadContacts() {
	if _, err := b.wc.Store.Contacts.GetAllContacts(context.Background()); err != nil {
		b.Log.Errorf("error on update of contacts: %v", err)
	}

	allcontacts, err := b.wc.Store.Contacts.GetAllContacts(context.Background())
	if err != nil {
		b.Log.Errorf("error on update of contacts: %v", err)
	}

	if len(allcontacts) > 0 {
		b.contacts = allcontacts
	}
}

// pollCreation returns the poll payload across the E2E envelope versions.
func pollCreation(msg *waE2E.Message) *waE2E.PollCreationMessage {
	for _, poll := range []*waE2E.PollCreationMessage{
		msg.GetPollCreationMessage(),
		msg.GetPollCreationMessageV2(),
		msg.GetPollCreationMessageV3(),
	} {
		if poll != nil {
			return poll
		}
	}

	return nil
}

// pollText renders a poll as plain text for bridges without poll support.
func pollText(poll *waE2E.PollCreationMessage) string {
	var text strings.Builder

	text.WriteString("Poll: " + poll.GetName())

	for _, option := range poll.GetOptions() {
		text.WriteString("\n- " + option.GetOptionName())
	}

	return text.String()
}

// resolveLID maps a hidden-sender JID (@lid) to its phone-number JID through
// lookup. WhatsApp increasingly hides senders behind LIDs; without the mapping
// nicks, avatars and identity links fall back to opaque IDs. When the mapping is
// unknown the original JID is kept so the message is never dropped.
func resolveLID(jid types.JID, lookup func(types.JID) (types.JID, error)) types.JID {
	if jid.Server != types.HiddenUserServer {
		return jid
	}

	pn, err := lookup(jid.ToNonAD())
	if err != nil || pn.IsEmpty() {
		return jid
	}

	return pn.ToNonAD()
}

// senderUser returns the user-facing sender identity: the phone-number JID when
// WhatsApp hides the sender behind a LID, the raw JID otherwise.
func (b *Bwhatsapp) senderUser(jid types.JID) types.JID {
	return resolveLID(jid, func(lid types.JID) (types.JID, error) {
		return b.wc.Store.LIDs.GetPNForLID(context.Background(), lid)
	})
}

func (b *Bwhatsapp) getSenderName(info types.MessageInfo) string {
	// Parse AD JID
	senderJid := b.senderUser(info.Sender)

	sender, exists := b.contacts[senderJid]

	if !exists || (sender.FullName == "" && sender.FirstName == "") {
		b.reloadContacts() // Contacts may need to be reloaded
		sender, exists = b.contacts[senderJid]
	}

	if exists && sender.FullName != "" {
		return sender.FullName
	}

	if info.PushName != "" {
		return info.PushName
	}

	if exists && sender.FirstName != "" {
		return sender.FirstName
	}

	return "Someone"
}

func (b *Bwhatsapp) getSenderNameFromJID(senderJid types.JID) string {
	senderJid = b.senderUser(senderJid)

	sender, exists := b.contacts[senderJid]

	if !exists || (sender.FullName == "" && sender.FirstName == "") {
		b.reloadContacts() // Contacts may need to be reloaded
		sender, exists = b.contacts[senderJid]
	}

	if exists && sender.FullName != "" {
		return sender.FullName
	}

	if exists && sender.FirstName != "" {
		return sender.FirstName
	}

	if sender.PushName != "" {
		return sender.PushName
	}

	return "Someone"
}

func (b *Bwhatsapp) getSenderNotify(senderJid types.JID) string {
	senderJid = b.senderUser(senderJid)

	sender, exists := b.contacts[senderJid]

	if !exists || (sender.FullName == "" && sender.PushName == "" && sender.FirstName == "") {
		b.reloadContacts() // Contacts may need to be reloaded
		sender, exists = b.contacts[senderJid]
	}

	if !exists {
		return "someone"
	}

	if exists && sender.FullName != "" {
		return sender.FullName
	}

	if exists && sender.PushName != "" {
		return sender.PushName
	}

	if exists && sender.FirstName != "" {
		return sender.FirstName
	}

	return "someone"
}

// avatarTimeout limits how long a photo can hold the message it goes with.
const avatarTimeout = 10 * time.Second

// avatar returns the address of the photo of a sender in a bridged chat. It is
// asked for once, when it is first needed: asking for all the contacts at the
// start is a burst of requests that no person makes.
func (b *Bwhatsapp) avatar(chat, sender types.JID) string {
	if _, bridged := b.Channels[chat.String()+b.Account]; !bridged {
		return ""
	}

	jid := b.senderUser(sender)

	if known, asked := b.avatars.Get(jid); asked {
		return known
	}

	ctx, cancel := context.WithTimeout(context.Background(), avatarTimeout)
	defer cancel()

	address, err := b.picture(ctx, jid)
	if err != nil {
		b.Log.Debugf("Could not get a profile photo: %v", rootCause(err))
	}

	b.avatars.Add(jid, address)

	return address
}

func (b *Bwhatsapp) profilePicture(ctx context.Context, jid types.JID) (string, error) {
	params := new(whatsmeow.GetProfilePictureParams)
	params.Preview = true

	info, err := b.wc.GetProfilePictureInfo(ctx, jid, params)
	if err != nil || info == nil {
		return "", err
	}

	return info.URL, nil
}

func isGroupJid(identifier string) bool {
	return strings.HasSuffix(identifier, "@g.us") ||
		strings.HasSuffix(identifier, "@temp") ||
		strings.HasSuffix(identifier, "@broadcast")
}

// isDirectJid reports whether identifier is a one-to-one chat JID (self, user
// or device) rather than a group, broadcast or a plain name.
func isDirectJid(identifier string) bool {
	jid, err := types.ParseJID(identifier)
	if err != nil {
		return false
	}

	switch jid.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.LegacyUserServer:
		return true
	default:
		return false
	}
}

func (b *Bwhatsapp) getDevice() (*store.Device, error) {
	device := &store.Device{}

	storeContainer, err := sqlstore.New(context.Background(), "sqlite", "file:"+b.Config.GetString("sessionfile")+".db?_pragma=foreign_keys(1)&_pragma=busy_timeout=10000", nil)
	if err != nil {
		return device, fmt.Errorf("failed to connect to database: %v", err)
	}

	device, err = storeContainer.GetFirstDevice(context.Background())
	if err != nil {
		return device, fmt.Errorf("failed to get device: %v", err)
	}

	return device, nil
}

func (b *Bwhatsapp) getNewReplyContext(parentID string) (*waE2E.ContextInfo, error) {
	replyInfo, err := b.parseMessageID(parentID)
	if err != nil {
		return nil, err
	}

	sender := fmt.Sprintf("%s@%s", replyInfo.Sender.User, replyInfo.Sender.Server)
	ctx := &waE2E.ContextInfo{
		StanzaID:      &replyInfo.MessageID,
		Participant:   &sender,
		QuotedMessage: &waE2E.Message{Conversation: new("")},
	}

	return ctx, nil
}

// sendEdit replaces the content of messageID in chat with text. An edit
// creates no message of its own, so it returns "".
func (b *Bwhatsapp) sendEdit(chat types.JID, messageID types.MessageID, text string) (string, error) {
	if messageID == "" {
		return "", nil
	}

	edit := b.wc.BuildEdit(chat, messageID, &waE2E.Message{Conversation: &text})

	return "", b.send(chat, edit, b.wc.GenerateMessageID())
}

func (b *Bwhatsapp) parseMessageID(id string) (*Replyable, error) {
	// No message ID in case action is executed on a message sent before the bridge was started
	// and then the bridge cache doesn't have this message ID mapped
	if id == "" {
		return &Replyable{MessageID: id}, nil
	}

	replyInfo := strings.Split(id, "/")

	if len(replyInfo) == 2 {
		sender, err := types.ParseJID(replyInfo[0])

		if err == nil {
			return &Replyable{
				MessageID: types.MessageID(replyInfo[1]),
				Sender:    sender,
			}, nil
		}
	}

	err := fmt.Errorf("MessageID does not match format of {senderJID}:{messageID} : \"%s\"", id)

	return &Replyable{MessageID: id}, err
}

// getParentIdFromCtx returns the bridge ID of the message quoted in ci, or ""
// when ci does not identify a quoted message. The author of the quoted message
// is only known when WhatsApp sends its participant JID; without it the parent
// cannot be addressed.
func getParentIdFromCtx(ci *waE2E.ContextInfo) string {
	if ci.GetStanzaID() == "" || ci.GetParticipant() == "" {
		return ""
	}

	senderJid, err := types.ParseJID(ci.GetParticipant())
	if err != nil {
		return ""
	}

	return getMessageIdFormat(senderJid, ci.GetStanzaID())
}

// getRevokedMessageID returns the bridge ID of the message revoked by the
// revoke protocol message described by info and key.
//
// The key only carries a participant when a group admin revokes someone else's
// message. Otherwise the revoked message belongs to the sender of the revoke,
// which is the case for every revoke in a direct chat.
func getRevokedMessageID(info types.MessageInfo, key *waCommon.MessageKey) (string, error) {
	sender, err := revokedSender(info, key)
	if err != nil {
		return "", err
	}

	return getMessageIdFormat(sender, key.GetID()), nil
}

// revokedSender returns who sent the message getRevokedMessageID identifies.
func revokedSender(info types.MessageInfo, key *waCommon.MessageKey) (types.JID, error) {
	if key.GetID() == "" {
		return types.EmptyJID, errRevokeWithoutTarget
	}

	if participant := key.GetParticipant(); participant != "" {
		parsed, err := types.ParseJID(participant)
		if err != nil {
			return types.EmptyJID, fmt.Errorf("%w: message %s", errRevokeAuthor, key.GetID())
		}

		return parsed, nil
	}

	return info.Sender, nil
}

func getMessageIdFormat(jid types.JID, messageID string) string {
	// we're crafting our own JID str as AD JID format messes with how stuff looks on a webclient
	jidStr := fmt.Sprintf("%s@%s", jid.User, jid.Server)
	return fmt.Sprintf("%s/%s", jidStr, messageID)
}

// getReactionParentID returns the gateway ID of the message a reaction refers to.
//
// The reaction key is built by the reacting client: FromMe is relative to the
// reactor, and Participant is only set in groups when the reacted message was
// written by someone else than the reactor. ownJID is the bridge account, which
// authored the reacted message when a peer reacts in a direct chat to a message
// that is not their own.
func getReactionParentID(key *waCommon.MessageKey, info types.MessageInfo, ownJID types.JID) (string, error) {
	if key.GetID() == "" {
		return "", errReactionWithoutMessage
	}

	switch {
	case key.GetParticipant() != "":
		author, err := types.ParseJID(key.GetParticipant())
		if err != nil {
			return "", fmt.Errorf("failed to parse reacted message author %q: %w", key.GetParticipant(), err)
		}

		return getMessageIdFormat(author, key.GetID()), nil
	case key.GetFromMe():
		return getMessageIdFormat(info.Sender, key.GetID()), nil
	case isGroupJid(info.Chat.String()):
		return "", fmt.Errorf("%w: message %q", errReactionWithoutAuthor, key.GetID())
	default:
		return getMessageIdFormat(ownJID, key.GetID()), nil
	}
}
