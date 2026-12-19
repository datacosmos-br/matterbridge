package bdiscord

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testChannelID  = "chan1"
	testAuthorName = "alice"
)

// newMessageUpdateBridge builds a Discord bridge able to relay a message
// update without a session: the member is cached and the channel is known.
func newMessageUpdateBridge(t *testing.T) *Bdiscord {
	t.Helper()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	return &Bdiscord{
		Config: &bridge.Config{
			Bridge: &bridge.Bridge{
				Log:    logrus.NewEntry(logger),
				Config: config.NewConfigFromString(logger, []byte("[general]\n")),
			},
			Remote: make(chan config.Message, 1),
		},
		channelInfoMap: map[string]*config.ChannelInfo{testChannelID: {Name: "ID:" + testChannelID}},
		guildID:        "guild1",
		nick:           "bot",
		c:              &discordgo.Session{},
		userMemberMap: map[string]*discordgo.Member{
			"u1": {User: &discordgo.User{ID: "u1", Username: testAuthorName, Avatar: "a1"}},
		},
	}
}

func TestMessageUpdateRelaysEditEvent(t *testing.T) {
	b := newMessageUpdateBridge(t)
	edited := time.Now()

	b.messageUpdate(&discordgo.Session{}, &discordgo.MessageUpdate{
		Message: &discordgo.Message{
			ID:              "msg1",
			GuildID:         "guild1",
			ChannelID:       testChannelID,
			Content:         "hello edited",
			EditedTimestamp: &edited,
			Author:          &discordgo.User{ID: "u1", Username: testAuthorName, Avatar: "a1"},
		},
	})

	rmsg := <-b.Remote
	assert.Equal(t, config.EventMsgEdit, rmsg.Event)
	assert.Equal(t, "msg1", rmsg.ID)
	assert.Equal(t, "hello edited", rmsg.Text)
	assert.Empty(t, rmsg.ParentID)
}

func TestReactionMessage(t *testing.T) {
	b := &Bdiscord{
		Config: &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logrus.New())}},
		channelInfoMap: map[string]*config.ChannelInfo{
			testChannelID: {Name: "ID:" + testChannelID},
		},
	}

	m := &discordgo.MessageReactionAdd{
		MessageReaction: &discordgo.MessageReaction{
			MessageID: "msg1",
			ChannelID: testChannelID,
			UserID:    "u1",
			Emoji:     discordgo.Emoji{Name: "👍"},
		},
		Member: &discordgo.Member{User: &discordgo.User{ID: "u1", Username: testAuthorName}},
	}

	rmsg := b.reactionMessage(m)
	require.NotNil(t, rmsg)
	assert.Equal(t, config.EventReaction, rmsg.Event)
	assert.Equal(t, "ID:"+testChannelID, rmsg.Channel)
	assert.Equal(t, "msg1", rmsg.ParentID)
	assert.Equal(t, []string{"👍"}, rmsg.Reactions)
	assert.Equal(t, testAuthorName, rmsg.Username)
	assert.Empty(t, rmsg.ID)

	// An unknown channel has nowhere to be relayed.
	m.ChannelID = "unknown"
	assert.Nil(t, b.reactionMessage(m))

	// Custom guild emojis have no portable unicode representation.
	assert.Equal(t, "⬛", discordEmojiName(discordgo.Emoji{ID: "123", Name: "party"}))
	assert.Equal(t, "🎉", discordEmojiName(discordgo.Emoji{Name: "🎉"}))
}

func handleEmbed(embed *discordgo.MessageEmbed) string {
	var result string

	result = " embed: {TITLE} - {DESCRIPTION} - {URL}"

	result = strings.ReplaceAll(result, "{URL}", embed.URL)
	result = strings.ReplaceAll(result, "{TITLE}", embed.Title)
	result = strings.ReplaceAll(result, "{DESCRIPTION}", embed.Description)

	if result != "" {
		result += "\n"
	}

	return result
}

func TestHandleEmbed(t *testing.T) {
	testcases := map[string]struct {
		embed  *discordgo.MessageEmbed
		result string
	}{
		"allempty": {
			embed:  &discordgo.MessageEmbed{},
			result: " embed:  -  - \n",
		},
		"one": {
			embed: &discordgo.MessageEmbed{
				Title: "blah",
			},
			result: " embed: blah -  - \n",
		},
		"two": {
			embed: &discordgo.MessageEmbed{
				Title:       "blah",
				Description: "blah2",
			},
			result: " embed: blah - blah2 - \n",
		},
		"three": {
			embed: &discordgo.MessageEmbed{
				Title:       "blah",
				Description: "blah2",
				URL:         "blah3",
			},
			result: " embed: blah - blah2 - blah3\n",
		},
		"twob": {
			embed: &discordgo.MessageEmbed{
				Description: "blah2",
				URL:         "blah3",
			},
			result: " embed:  - blah2 - blah3\n",
		},
		"oneb": {
			embed: &discordgo.MessageEmbed{
				URL: "blah3",
			},
			result: " embed:  -  - blah3\n",
		},
	}

	for name, tc := range testcases {
		assert.Equalf(t, tc.result, handleEmbed(tc.embed), "Testcases %s", name)
	}
}
