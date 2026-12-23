package bwhatsapp

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"math"

	"github.com/matterbridge-org/matterbridge/internal/archive"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The kinds of archived messages.
const (
	kindText     = "text"
	kindImage    = "image"
	kindVideo    = "video"
	kindAudio    = "audio"
	kindDocument = "document"
	kindSticker  = "sticker"
	kindPoll     = "poll"
	kindReaction = "reaction"
	kindContact  = "contact"
	kindLocation = "location"
	kindOther    = "other"
)

// maxWrappers bounds how deep a message is looked for inside its wrappers.
const maxWrappers = 32

var (
	errEditWithoutTarget = errors.New("edit without target or content")
	errNoDecryption      = errors.New("no connection to decrypt with")
	errSecretNonce       = errors.New("encrypted content with a nonce of the wrong size")

	errReactionWithoutTarget = errors.New("reaction without target")
)

// isArchivedChat excludes status broadcasts and newsletters.
func isArchivedChat(chat types.JID) bool {
	return chat != types.StatusBroadcastJID && chat.Server != types.NewsletterServer
}

// unwrap returns the message inside all its wrappers, in any order and nesting,
// and whether one of them marks an edit.
func unwrap(msg *waE2E.Message) (*waE2E.Message, bool) {
	edited := false

	for range maxWrappers {
		inner, wrapper := unwrapOnce(msg)
		if inner == nil {
			break
		}

		edited = edited || wrapper == "editedMessage"
		msg = inner
	}

	return msg, edited
}

// unwrapOnce returns the message in the wrapper that msg carries, and the name
// of its field, or nil.
func unwrapOnce(msg *waE2E.Message) (*waE2E.Message, protoreflect.Name) {
	var (
		inner *waE2E.Message
		name  protoreflect.Name
	)

	msg.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Message() == nil || field.IsList() || field.IsMap() {
			return true
		}

		switch wrapper := value.Message().Interface().(type) {
		case *waE2E.FutureProofMessage:
			inner = wrapper.GetMessage()
		case *waE2E.DeviceSentMessage:
			inner = wrapper.GetMessage()
		}

		name = field.Name()

		return inner == nil
	})

	return inner, name
}

// archiveChange converts a message event into the change it makes to the
// archive: a message, an edit or a delete. The batch is empty when there is
// nothing to archive.
func archiveChange(evt *events.Message, source archive.Source) (archive.Batch, error) {
	if !isArchivedChat(evt.Info.Chat) {
		return archive.Batch{}, nil
	}

	// The event is unwrapped by whatsmeow only in one order, and ParseWebMessage
	// replaces the content of an edit; the raw message has it all.
	msg, edited := unwrap(evt.RawMessage)

	protocol := msg.GetProtocolMessage()
	if protocol != nil {
		switch protocol.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			return revokeChange(evt, protocol)
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			return editChange(evt, source, protocol.GetKey().GetID(), protocol.GetEditedMessage())
		default:
			return archive.Batch{}, nil
		}
	}

	if edited {
		return editChange(evt, source, evt.Info.ID, msg)
	}

	if !hasContent(msg) {
		// A live event without content only carries keys; its message comes in
		// another event with the same ID.
		if evt.SourceWebMsg == nil {
			return archive.Batch{}, nil
		}

		return keyOnlyChange(evt.Info, evt.SourceWebMsg, source), nil
	}

	raw, err := proto.Marshal(evt.RawMessage)
	if err != nil {
		return archive.Batch{}, fmt.Errorf("encode message %s in %s: %w", evt.Info.ID, evt.Info.Chat, err)
	}

	archived := newArchiveMessage(evt.Info, source)
	archived.Raw = raw
	archived.Kind, archived.Text, archived.ReplyTo, archived.Media = messageContent(msg)

	return archive.Batch{Messages: []archive.Message{archived}}, nil
}

func archiveKey(info types.MessageInfo, id types.MessageID) archive.MessageKey {
	return archive.MessageKey{Chat: info.Chat.ToNonAD().String(), Sender: info.Sender.ToNonAD().String(), ID: id}
}

func newArchiveMessage(info types.MessageInfo, source archive.Source) archive.Message {
	return archive.Message{ //nolint:exhaustruct_v5
		MessageKey: archiveKey(info, info.ID),
		Time:       info.Timestamp,
		FromMe:     info.IsFromMe,
		SenderName: info.PushName,
		Kind:       kindOther,
		Source:     source,
	}
}

// keyOnlyChange stores a history message without content by its key, so that a
// later full copy completes it. A message deleted before the sync comes this way.
func keyOnlyChange(info types.MessageInfo, web *waWeb.WebMessageInfo, source archive.Source) archive.Batch {
	batch := archive.Batch{Messages: []archive.Message{newArchiveMessage(info, source)}} //nolint:exhaustruct_v5

	stub := web.GetMessageStubType()
	if stub == waWeb.WebMessageInfo_REVOKE || stub == waWeb.WebMessageInfo_ADMIN_REVOKE {
		batch.Deletes = []archive.Delete{{MessageKey: archiveKey(info, info.ID), Time: info.Timestamp}}
	}

	return batch
}

func revokeChange(evt *events.Message, protocol *waE2E.ProtocolMessage) (archive.Batch, error) {
	info := evt.Info

	sender, err := revokedSender(info, protocol.GetKey())
	if err != nil {
		return archive.Batch{}, err
	}

	info.Sender = sender

	return archive.Batch{Deletes: []archive.Delete{ //nolint:exhaustruct_v5
		{MessageKey: archiveKey(info, protocol.GetKey().GetID()), Time: info.Timestamp},
	}}, nil
}

// editChange returns the edit of target. One to content of an unknown kind stays
// a message of its own, as it would erase the text of the target.
func editChange(evt *events.Message, source archive.Source, target types.MessageID, content *waE2E.Message) (archive.Batch, error) {
	content, _ = unwrap(content)
	if target == "" || !hasContent(content) {
		return archive.Batch{}, fmt.Errorf("%w: %s in %s", errEditWithoutTarget, evt.Info.ID, evt.Info.Chat)
	}

	raw, err := proto.Marshal(evt.RawMessage)
	if err != nil {
		return archive.Batch{}, fmt.Errorf("encode edit %s in %s: %w", evt.Info.ID, evt.Info.Chat, err)
	}

	edited := newArchiveMessage(evt.Info, source)
	edited.Raw = raw
	edited.Kind, edited.Text, edited.ReplyTo, edited.Media = messageContent(content)

	if edited.Kind == kindOther {
		return archive.Batch{Messages: []archive.Message{edited}}, nil //nolint:exhaustruct_v5
	}

	return archive.Batch{Edits: []archive.Edit{ //nolint:exhaustruct_v5
		{MessageKey: archiveKey(evt.Info, target), Time: evt.Info.Timestamp, Text: edited.Text, Raw: raw},
	}}, nil
}

// isSecretEdit reports whether secret replaces the content of its target. A new
// poll option does not: it only adds to it.
func isSecretEdit(secret *waE2E.SecretEncryptedMessage) bool {
	switch secret.GetSecretEncType() {
	case waE2E.SecretEncryptedMessage_MESSAGE_EDIT, waE2E.SecretEncryptedMessage_EVENT_EDIT, waE2E.SecretEncryptedMessage_POLL_EDIT:
		return true
	default:
		return false
	}
}

// secretEditContent returns the new content of the target of secret. whatsmeow
// returns what was encrypted as it is: an edit, or the content alone. Content of
// an unknown kind is an error, as it would erase the text of the target.
func secretEditContent(secret *waE2E.SecretEncryptedMessage, decrypted *waE2E.Message) (*waE2E.Message, error) {
	content, _ := unwrap(decrypted)

	protocol := content.GetProtocolMessage()
	if protocol.GetType() == waE2E.ProtocolMessage_MESSAGE_EDIT {
		content, _ = unwrap(protocol.GetEditedMessage())
	}

	if secret.GetTargetMessageKey().GetID() == "" || !hasContent(content) {
		return nil, errEditWithoutTarget
	}

	edited := new(archive.Message)
	edited.Kind, edited.Text, edited.ReplyTo, edited.Media = messageContent(content)

	if edited.Kind == kindOther {
		return nil, errEditWithoutTarget
	}

	return content, nil
}

// hasContent reports whether msg carries more than encryption keys and metadata.
func hasContent(msg *waE2E.Message) bool {
	found := false

	msg.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		switch field.Name() {
		case "senderKeyDistributionMessage", "fastRatchetKeySenderKeyDistributionMessage", "messageContextInfo":
			return true
		default:
			found = true
			return false
		}
	})

	return found
}

// messageContent returns the kind, text, reply target and media of a message.
func messageContent(msg *waE2E.Message) (string, string, string, *archive.Media) {
	if comment := commentContent(msg); comment != nil {
		kind, text, _, media := messageContent(comment)
		return kind, text, msg.GetCommentMessage().GetTargetMessageKey().GetID(), media
	}

	kind, text, media := mediaContent(msg)
	if media != nil {
		return kind, text, replyTarget(msg), media
	}

	switch {
	case msg.Conversation != nil:
		return kindText, msg.GetConversation(), "", nil
	case msg.GetExtendedTextMessage() != nil:
		return kindText, msg.GetExtendedTextMessage().GetText(), replyTarget(msg), nil
	case msg.GetReactionMessage() != nil:
		return kindReaction, msg.GetReactionMessage().GetText(), msg.GetReactionMessage().GetKey().GetID(), nil
	case archivedPoll(msg) != nil:
		return kindPoll, pollText(archivedPoll(msg)), replyTarget(msg), nil
	case msg.GetContactMessage() != nil:
		return kindContact, msg.GetContactMessage().GetDisplayName(), replyTarget(msg), nil
	case msg.GetContactsArrayMessage() != nil:
		return kindContact, msg.GetContactsArrayMessage().GetDisplayName(), replyTarget(msg), nil
	case msg.GetLocationMessage() != nil:
		return kindLocation, msg.GetLocationMessage().GetName(), replyTarget(msg), nil
	case msg.GetLiveLocationMessage() != nil:
		return kindLocation, msg.GetLiveLocationMessage().GetCaption(), replyTarget(msg), nil
	}

	if card := cardText(msg); card != "" {
		return kindText, card, replyTarget(msg), nil
	}

	return kindOther, "", replyTarget(msg), nil
}

// commentContent returns the message that a comment on another one carries, or nil.
func commentContent(msg *waE2E.Message) *waE2E.Message {
	inner := msg.GetCommentMessage().GetMessage()
	if inner == nil {
		return nil
	}

	inner, _ = unwrap(inner)

	return inner
}

// archivedPoll also returns the polls that are not relayed.
func archivedPoll(msg *waE2E.Message) *waE2E.PollCreationMessage {
	return cmp.Or(pollCreation(msg), msg.GetPollCreationMessageV5(), msg.GetPollCreationMessageV6())
}

// replyTarget returns the ID of the message msg replies to.
func replyTarget(msg *waE2E.Message) string {
	target := ""

	msg.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Message() == nil || field.IsList() || field.IsMap() {
			return true
		}

		content, ok := value.Message().Interface().(interface{ GetContextInfo() *waE2E.ContextInfo })
		if ok {
			target = content.GetContextInfo().GetStanzaID()
		}

		return target == ""
	})

	return target
}

// mediaFile is what every WhatsApp media message tells about its file.
type mediaFile interface {
	whatsmeow.DownloadableMessage
	GetMimetype() string
	GetFileLength() uint64
}

// messageFile returns the kind and the first file of a message, or nil. It is the
// only place that knows where a file can be.
func messageFile(msg *waE2E.Message) (string, mediaFile) {
	if comment := commentContent(msg); comment != nil {
		return messageFile(comment)
	}

	switch {
	case msg.GetPtvMessage() != nil:
		return kindVideo, msg.GetPtvMessage()
	case msg.GetAudioMessage() != nil:
		return kindAudio, msg.GetAudioMessage()
	case msg.GetStickerMessage() != nil:
		return kindSticker, msg.GetStickerMessage()
	}

	for _, header := range fileHeaders(msg) {
		switch {
		case header.GetImageMessage() != nil:
			return kindImage, header.GetImageMessage()
		case header.GetVideoMessage() != nil:
			return kindVideo, header.GetVideoMessage()
		case header.GetDocumentMessage() != nil:
			return kindDocument, header.GetDocumentMessage()
		}
	}

	return "", nil
}

// mediaContent returns the kind, text and file of a message with media. The bytes
// of videos and stickers are never kept.
func mediaContent(msg *waE2E.Message) (string, string, *archive.Media) {
	kind, file := messageFile(msg)
	if file == nil {
		return "", "", nil
	}

	media := &archive.Media{ //nolint:exhaustruct_v5
		MIME:   file.GetMimetype(),
		Size:   int64(min(file.GetFileLength(), math.MaxInt64)), //nolint:gosec // bounded by min
		SHA256: hex.EncodeToString(file.GetFileSHA256()),
		State:  archive.MediaPending,
	}

	if doc, ok := file.(*waE2E.DocumentMessage); ok {
		media.Name = doc.GetFileName()
	}

	if kind == kindVideo || kind == kindSticker {
		media.State, media.Reason = archive.MediaSkipped, kind+" files are not archived"
	}

	return kind, joinText(captionText(msg), captionText(instantHeader(msg)), msg.GetPtvMessage().GetCaption(), cardText(msg)), media
}
