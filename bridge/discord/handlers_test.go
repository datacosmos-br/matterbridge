package bdiscord

import (
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReactionMessage(t *testing.T) {
	b := &Bdiscord{
		Config: &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logrus.New())}},
		channelInfoMap: map[string]*config.ChannelInfo{
			"chan1": {Name: "ID:chan1"},
		},
	}

	m := &discordgo.MessageReactionAdd{
		MessageReaction: &discordgo.MessageReaction{
			MessageID: "msg1",
			ChannelID: "chan1",
			UserID:    "u1",
			Emoji:     discordgo.Emoji{Name: "👍"},
		},
		Member: &discordgo.Member{User: &discordgo.User{ID: "u1", Username: "alice"}},
	}

	rmsg := b.reactionMessage(m)
	require.NotNil(t, rmsg)
	assert.Equal(t, config.EventReaction, rmsg.Event)
	assert.Equal(t, "ID:chan1", rmsg.Channel)
	assert.Equal(t, "msg1", rmsg.ParentID)
	assert.Equal(t, []string{"👍"}, rmsg.Reactions)
	assert.Equal(t, "alice", rmsg.Username)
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
