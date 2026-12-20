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
)

const (
	testChannelID = "chan1"
	testAuthor    = "alice"
	testUserID    = "u1"
)

func TestMessageUpdateRelaysEditEvent(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	b := &Bdiscord{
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
			testUserID: {User: &discordgo.User{ID: testUserID, Username: testAuthor, Avatar: "a1"}},
		},
	}

	edited := time.Now()
	b.messageUpdate(&discordgo.Session{}, &discordgo.MessageUpdate{
		Message: &discordgo.Message{
			ID:              "msg1",
			GuildID:         "guild1",
			ChannelID:       testChannelID,
			Content:         "hello edited",
			EditedTimestamp: &edited,
			Author:          &discordgo.User{ID: testUserID, Username: testAuthor, Avatar: "a1"},
		},
	})

	rmsg := <-b.Remote
	assert.Equal(t, config.EventMsgEdit, rmsg.Event)
	assert.Equal(t, "msg1", rmsg.ID)
	assert.Equal(t, "hello edited", rmsg.Text)
	assert.Empty(t, rmsg.ParentID)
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
