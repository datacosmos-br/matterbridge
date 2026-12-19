package bdiscord

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/discord/transmitter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForumThreadTarget(t *testing.T) {
	testcases := map[string]struct {
		options                  config.ChannelOptions
		channelID                string
		expectedWebhookChannelID string
		expectedThreadID         string
	}{
		"regular channel": {
			channelID:                "1",
			expectedWebhookChannelID: "1",
		},
		"regular channel with a webhook URL": {
			options:                  config.ChannelOptions{WebhookURL: "https://discord.com/api/webhooks/1234/abcd"},
			channelID:                "1",
			expectedWebhookChannelID: "1",
		},
		"forum thread": {
			options:                  config.ChannelOptions{ForumID: "2"},
			channelID:                "1",
			expectedWebhookChannelID: "2",
			expectedThreadID:         "1",
		},
	}

	for testname, testcase := range testcases {
		webhookChannelID, threadID := forumThreadTarget(testcase.options, testcase.channelID)
		assert.Equalf(t, testcase.expectedWebhookChannelID, webhookChannelID, "Should have used the expected webhook channel for testcase %s", testname)
		assert.Equalf(t, testcase.expectedThreadID, threadID, "Should have used the expected thread for testcase %s", testname)
	}
}

func TestRegisterChannelWebhooksOfForumThreads(t *testing.T) {
	b := &Bdiscord{
		Config: &bridge.Config{Bridge: &bridge.Bridge{Channels: map[string]config.ChannelInfo{
			"thread 11 of forum 1": {Name: "ID:11", Options: config.ChannelOptions{ForumID: "1"}},
			"thread 12 of forum 1": {Name: "ID:12", Options: config.ChannelOptions{ForumID: "1"}},
			"thread 21 of forum 2": {Name: "ID:21", Options: config.ChannelOptions{
				WebhookURL: "https://discord.com/api/webhooks/1234/abcd",
				ForumID:    "2",
			}},
		}}},
		useAutoWebhooks: true,
		transmitter:     transmitter.New(nil, "guild", "title", true),
	}

	webhookChannelIDs, err := b.registerChannelWebhooks()
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, webhookChannelIDs, "Threads of the same forum should share the forum's auto webhook")

	assert.True(t, b.transmitter.HasWebhook("1234"))
	assert.True(t, b.transmitter.AddWebhook("2", &discordgo.Webhook{ID: "5678"}),
		"The WebhookURL of a forum thread should be registered under the forum ID")
	assert.False(t, b.transmitter.AddWebhook("21", &discordgo.Webhook{ID: "5678"}),
		"The WebhookURL of a forum thread should not be registered under the thread ID")
}
