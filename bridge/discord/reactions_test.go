package bdiscord

import (
	"io"
	"net/http"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

const (
	testGuild   = "guild"
	testBot     = "bot"
	testChannel = "42"
)

func newReactionTestBridge() (*Bdiscord, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "discord.test", logrus.NewEntry(logger)

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 1)

	var b Bdiscord

	b.Config, b.guildID, b.userID = &cfg, testGuild, testBot

	var channel config.ChannelInfo

	channel.Name = "ID:" + testChannel
	b.channelInfoMap = map[string]*config.ChannelInfo{channel.Name + "discord.test": &channel}

	return &b, cfg.Remote
}

type reactionCase struct {
	guild, user, emojiID, event string
	forwarded                   bool
}

func TestHandleReaction(t *testing.T) {
	const ann = "ann"

	tests := map[string]reactionCase{
		"added by a user":         {testGuild, ann, "", config.EventReactionAdd, true},
		"removed by a user":       {testGuild, ann, "", config.EventReactionRemove, true},
		"from another guild":      {"other", ann, "", config.EventReactionAdd, false},
		"the bot's own reaction":  {testGuild, testBot, "", config.EventReactionAdd, false},
		"custom emoji is dropped": {testGuild, ann, "123", config.EventReactionAdd, false},
	}

	for name, tc := range tests {
		b, remote := newReactionTestBridge()

		var r discordgo.MessageReaction

		r.GuildID, r.UserID, r.ChannelID, r.MessageID = tc.guild, tc.user, testChannel, "msg"
		r.Emoji.ID, r.Emoji.Name = tc.emojiID, "👍"

		b.handleReaction(&r, tc.event)

		if !tc.forwarded {
			assert.Emptyf(t, remote, "case '%s' failed", name)
			continue
		}

		if !assert.Lenf(t, remote, 1, "case '%s' failed", name) {
			continue
		}

		msg := <-remote
		assert.Equalf(t, tc.event, msg.Event, "case '%s' failed", name)
		assert.Equalf(t, "msg", msg.ID, "case '%s' failed", name)
		assert.Equalf(t, "👍", msg.Text, "case '%s' failed", name)
		assert.Equalf(t, tc.user, msg.UserID, "case '%s' failed", name)
		assert.Equalf(t, "ID:"+testChannel, msg.Channel, "case '%s' failed", name)
	}
}

// roundTripFunc lets a test observe the REST calls a discordgo session makes.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendReactionSplitMessageUsesFirstID(t *testing.T) {
	var paths []string

	session, err := discordgo.New("Bot token")
	assert.NoError(t, err)

	session.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.Method+" "+r.URL.EscapedPath())

		return &http.Response{
			StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{}, Request: r,
		}, nil
	})}

	b, _ := newReactionTestBridge()
	b.c = session

	for _, event := range []string{config.EventReactionAdd, config.EventReactionRemove} {
		var msg config.Message

		msg.Event, msg.ID, msg.Text = event, "111;222", "👍"

		assert.NoError(t, b.sendReaction(&msg, testChannel))
	}

	if !assert.Len(t, paths, 2) {
		return
	}

	for _, p := range paths {
		assert.Contains(t, p, "/messages/111/reactions/")
		assert.NotContains(t, p, "222")
		assert.NotContains(t, p, "%3B")
	}
}
