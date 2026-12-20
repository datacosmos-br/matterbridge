package bwhatsapp

import (
	"io"
	"testing"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const testMessageID = "MSG"

func newReactionTestBridge() (*Bwhatsapp, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "whatsapp.test", logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte("[whatsapp.test]\nReactions=true\n"))

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 2)

	var b Bwhatsapp

	b.Config = &cfg
	b.reactions, _ = lru.New[string, string](10)
	b.wc = &whatsmeow.Client{Store: &store.Device{ID: &reactionOwnJID}}

	return &b, cfg.Remote
}

func newReaction(emoji string) *events.Message {
	participant, id, fromMe := "111@s.whatsapp.net", testMessageID, false

	var key waCommon.MessageKey

	key.Participant, key.ID, key.FromMe = &participant, &id, &fromMe

	var reaction waE2E.ReactionMessage

	reaction.Key, reaction.Text = &key, &emoji

	var content waE2E.Message

	content.ReactionMessage = &reaction

	var message events.Message

	message.Message = &content
	message.Info.Chat = types.NewJID("group", types.GroupServer)
	message.Info.Sender = types.NewJID("222", types.DefaultUserServer)

	return &message
}

// received returns what the bridge sent to the gateway, as "event emoji".
func received(remote chan config.Message) []string {
	var got []string

	for len(remote) > 0 {
		msg := <-remote
		got = append(got, msg.Event+" "+msg.Text)
	}

	return got
}

func TestHandleReaction(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReaction(newReaction("👍"))
	assert.Equal(t, []string{"reaction_add 👍"}, received(remote), "a new reaction is added")

	b.handleReaction(newReaction("❤"))
	assert.Equal(t, []string{"reaction_remove 👍", "reaction_add ❤"}, received(remote),
		"a different emoji replaces the old one")

	b.handleReaction(newReaction(""))
	assert.Equal(t, []string{"reaction_remove ❤"}, received(remote), "an empty reaction removes it")

	b.handleReaction(newReaction(""))
	assert.Empty(t, received(remote), "a removal of an unknown reaction has no emoji to remove")
}

func TestHandleReactionIDs(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReaction(newReaction("👍"))

	msg := <-remote
	assert.Equal(t, "111@s.whatsapp.net/MSG", msg.ID, "the ID has the format of the bridge's message IDs")
	assert.Equal(t, "222@s.whatsapp.net", msg.UserID)
	assert.Equal(t, "group@g.us", msg.Channel)
}

// The reaction key is relative to the reactor, so the reacted message is found the way
// getReactionParentID finds it, and a reaction whose message can't be found is dropped.
func TestHandleReactionTarget(t *testing.T) {
	tests := map[string]struct {
		chat     types.JID
		key      *waCommon.MessageKey
		expected string
	}{
		"group reaction to the reactor's own message": {
			chat:     reactionGroupJID,
			key:      &waCommon.MessageKey{FromMe: new(true), ID: new(testMessageID)},
			expected: reactionPeerJID.String() + "/MSG",
		},
		"direct chat reaction to a message sent by the bridge": {
			chat:     reactionPeerJID,
			key:      &waCommon.MessageKey{FromMe: new(false), ID: new(testMessageID)},
			expected: reactionOwnJID.String() + "/MSG",
		},
		"group reaction without the reacted message's author": {
			chat: reactionGroupJID,
			key:  &waCommon.MessageKey{FromMe: new(false), ID: new(testMessageID)},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			b, remote := newReactionTestBridge()

			message := newReaction("👍")
			message.Message.ReactionMessage.Key = tc.key
			message.Info.Chat, message.Info.Sender = tc.chat, reactionPeerJID

			b.handleReaction(message)

			if tc.expected == "" {
				assert.Empty(t, remote)
				return
			}

			if assert.Len(t, remote, 1) {
				assert.Equal(t, tc.expected, (<-remote).ID)
			}
		})
	}
}

// A reaction that could not be sent must not be remembered as shown, or the next attempt
// to show it would be skipped as no change.
func TestSendReactionFailureIsNotRecorded(t *testing.T) {
	b, _ := newReactionTestBridge()
	b.botReactions = helper.NewSingleReaction(10)
	b.wc = whatsmeow.NewClient(&store.Device{ID: &reactionOwnJID}, nil)

	msg := &config.Message{ID: testMessageID, Text: "👍", Event: config.EventReactionAdd, Channel: "group@g.us"}
	target := &Replyable{MessageID: testMessageID, Sender: reactionPeerJID}

	require.Error(t, b.sendReaction(msg, target), "the client is not connected")

	shown, changed := b.botReactions.Update(testMessageID, "👍", true)
	assert.Equal(t, "👍", shown)
	assert.True(t, changed, "the reaction was never shown")
}
