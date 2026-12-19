package bmatrix

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mautrix "maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	testBot    = id.UserID("@bot:example.org")
	testAnn    = id.UserID("@ann:example.org")
	testRoom   = id.RoomID("!room:example.org")
	testTarget = id.EventID("$message")
)

func newReactionTestBridge() (*Bmatrix, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "matrix.test", logrus.NewEntry(logger)

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 1)

	b, _ := New(&cfg).(*Bmatrix)
	b.UserID = testBot
	b.RoomMap[testRoom] = "general"

	return b, cfg.Remote
}

// redactedEvents are the events the stub homeserver serves, by event ID, as JSON.
var redactedEvents = map[string]string{
	"$reaction": `{"type":"m.reaction","sender":"@ann:example.org","event_id":"$reaction",` +
		`"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$message","key":"👍"}}}`,
	"$stripped": `{"type":"m.reaction","sender":"@ann:example.org","event_id":"$stripped","content":{}}`,
	"$ours": `{"type":"m.reaction","sender":"@bot:example.org","event_id":"$ours",` +
		`"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$message","key":"👍"}}}`,
	"$text": `{"type":"m.room.message","sender":"@ann:example.org","event_id":"$text","content":{}}`,
	"$encrypted": `{"type":"m.room.encrypted","sender":"@ann:example.org","event_id":"$encrypted","content":{}}`,
}

// newStubHomeserver serves redactedEvents and answers M_NOT_FOUND for any other request.
func newStubHomeserver(t *testing.T) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, eventID, ok := strings.Cut(r.URL.Path, "/event/")
		if body, found := redactedEvents[eventID]; ok && found {
			_, _ = io.WriteString(w, body)
			return
		}

		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"not found"}`)
	}))
	t.Cleanup(srv.Close)

	return srv
}

func newReactionTestBridgeWithServer(t *testing.T) (*Bmatrix, chan config.Message) {
	t.Helper()

	b, remote := newReactionTestBridge()

	mc, err := mautrix.NewClient(newStubHomeserver(t).URL, testBot, "token")
	require.NoError(t, err)

	b.mc = mc

	return b, remote
}

func newReactionEvent(sender id.UserID, reactionID id.EventID) *event.Event {
	var content event.ReactionEventContent

	content.RelatesTo.SetAnnotation(testTarget, "👍")

	var ev event.Event

	ev.Type, ev.Sender, ev.RoomID, ev.ID = event.EventReaction, sender, testRoom, reactionID
	ev.Content.Parsed = &content

	return &ev
}

func newRedaction(redacts id.EventID) *event.Event {
	var ev event.Event

	ev.Type, ev.Sender, ev.RoomID, ev.Redacts = event.EventRedaction, testAnn, testRoom, redacts

	return &ev
}

func TestHandleReactionEvent(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReactionEvent(context.Background(), newReactionEvent(testBot, "$ours"))
	assert.Empty(t, remote, "the bot's own reactions are not forwarded")

	b.handleReactionEvent(context.Background(), newReactionEvent(testAnn, "$reaction"))

	if !assert.Len(t, remote, 1) {
		return
	}

	msg := <-remote
	assert.Equal(t, config.EventReactionAdd, msg.Event)
	assert.Equal(t, testTarget.String(), msg.ID, "the ID is the message reacted to")
	assert.Equal(t, "👍", msg.Text)
	assert.Equal(t, testAnn.String(), msg.UserID)
	assert.Equal(t, "general", msg.Channel)

	// Removing the reaction redacts the reaction event.
	assert.True(t, b.handleReactionRedaction(context.Background(), newRedaction("$reaction"), "general"))

	if !assert.Len(t, remote, 1) {
		return
	}

	msg = <-remote
	assert.Equal(t, config.EventReactionRemove, msg.Event)
	assert.Equal(t, testTarget.String(), msg.ID)
	assert.Equal(t, testAnn.String(), msg.UserID, "the removal comes from whoever reacted")
}

func TestHandleReactionRedactionOfUncachedEvent(t *testing.T) {
	b, remote := newReactionTestBridgeWithServer(t)
	ctx := context.Background()

	assert.True(t, b.handleReactionRedaction(ctx, newRedaction("$reaction"), "general"))

	if assert.Len(t, remote, 1, "a reaction the bridge didn't see is removed from the fetched event") {
		msg := <-remote
		assert.Equal(t, config.EventReactionRemove, msg.Event)
		assert.Equal(t, testTarget.String(), msg.ID)
		assert.Equal(t, "👍", msg.Text)
		assert.Equal(t, testAnn.String(), msg.UserID)
		assert.Equal(t, "general", msg.Channel)
	}

	assert.True(t, b.handleReactionRedaction(ctx, newRedaction("$stripped"), "general"),
		"a reaction without its content is no message deletion")
	assert.True(t, b.handleReactionRedaction(ctx, newRedaction("$ours"), "general"),
		"the bot's own reaction is no message deletion")
	assert.Empty(t, remote, "reactions that can't be identified or are the bot's are not forwarded")

	assert.False(t, b.handleReactionRedaction(ctx, newRedaction("$text"), "general"), "messages stay deletions")
	assert.False(t, b.handleReactionRedaction(ctx, newRedaction("$encrypted"), "general"),
		"encrypted events stay deletions")
	assert.False(t, b.handleReactionRedaction(ctx, newRedaction("$missing"), "general"),
		"an event that can't be fetched stays a deletion")
	assert.Empty(t, remote)
}
