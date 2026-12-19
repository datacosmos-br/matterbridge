package bslack

import (
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReactionConversion(t *testing.T) {
	assert.Equal(t, "👍", slackReactionToUnicode("thumbsup"))
	assert.Equal(t, "👍", slackReactionToUnicode("+1"))
	assert.Equal(t, "👍", slackReactionToUnicode("thumbsup::skin-tone-2"))
	assert.Equal(t, ":not_an_emoji:", slackReactionToUnicode("not_an_emoji"))
	assert.Equal(t, "👍", slackReactionToUnicode(unicodeToSlackReaction("👍")))
}

func TestHandleReactionEvent(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	cfg := &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logger)}}
	b := newBridge(cfg)
	b.channels = &channels{channelsByID: map[string]*slack.Channel{"C1": {
		GroupConversation: slack.GroupConversation{
			Conversation: slack.Conversation{ID: "C1"},
			Name:         "general",
		},
	}}}
	b.users = &users{users: map[string]*slack.User{"U1": {ID: "U1", Name: "alice"}}}

	rmsg := b.handleReactionEvent("U1", "thumbsup", "C1", "TS1")
	require.NotNil(t, rmsg)
	assert.Equal(t, config.EventReaction, rmsg.Event)
	assert.Equal(t, "general", rmsg.Channel)
	assert.Equal(t, "TS1", rmsg.ParentID)
	assert.Equal(t, []string{"👍"}, rmsg.Reactions)
	assert.Equal(t, "alice", rmsg.Username)
	assert.Empty(t, rmsg.ID)

	// An unknown channel has nowhere to be relayed.
	assert.Nil(t, b.handleReactionEvent("U1", "thumbsup", "C2", "TS1"))
}

func TestHandleMessageTagsEdits(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	cfg := &bridge.Config{Bridge: &bridge.Bridge{
		Log:    logrus.NewEntry(logger),
		Config: config.NewConfigFromString(logger, []byte("[general]\n")),
	}}
	b := newBridge(cfg)
	b.channels = &channels{channelsByID: map[string]*slack.Channel{"C1": {
		GroupConversation: slack.GroupConversation{
			Conversation: slack.Conversation{ID: "C1"},
			Name:         "general",
		},
	}}}
	b.users = &users{users: map[string]*slack.User{"U1": {ID: "U1", Name: "alice"}}}

	rmsg, err := b.handleMessage(&slack.Msg{
		User:      "U1",
		Text:      "new text",
		Timestamp: "TS1",
		SubType:   "message_changed",
	}, "C1", true)
	require.NoError(t, err)
	require.NotNil(t, rmsg)
	assert.Equal(t, config.EventMsgEdit, rmsg.Event)
	assert.Equal(t, "TS1", rmsg.ID)
	assert.Equal(t, "new text", rmsg.Text)
}

func TestExtractTopicOrPurpose(t *testing.T) {
	testcases := map[string]struct {
		input          string
		wantChangeType string
		wantOutput     string
	}{
		"success - topic type":   {"@someone set channel topic: foo bar", "topic", "foo bar"},
		"success - purpose type": {"@someone set channel purpose: foo bar", "purpose", "foo bar"},
		"success - one line":     {"@someone set channel topic: foo bar", "topic", "foo bar"},
		"success - multi-line":   {"@someone set channel topic: foo\nbar", "topic", "foo\nbar"},
		"success - cleared":      {"@someone cleared channel topic", "topic", ""},
		"error - unhandled":      {"some unmatched message", "unknown", ""},
	}

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	cfg := &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logger)}}
	b := newBridge(cfg)
	for name, tc := range testcases {
		gotChangeType, gotOutput := b.extractTopicOrPurpose(tc.input)

		assert.Equalf(t, tc.wantChangeType, gotChangeType, "This testcase failed: %s", name)
		assert.Equalf(t, tc.wantOutput, gotOutput, "This testcase failed: %s", name)
	}
}
