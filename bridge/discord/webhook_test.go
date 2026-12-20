package bdiscord

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/discord/transmitter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newWebhookMessages(t *testing.T, webhookSent ...string) *lru.Cache[string, struct{}] {
	t.Helper()

	webhookMessages, err := lru.New[string, struct{}](webhookMessageCacheSize)
	require.NoError(t, err)

	for _, id := range webhookSent {
		webhookMessages.Add(id, struct{}{})
	}

	return webhookMessages
}

func TestPartitionDeleteIDs(t *testing.T) {
	testcases := map[string]struct {
		webhookSent        []string
		msgID              string
		expectedWebhookIDs []string
		expectedBotIDs     []string
	}{
		"empty message ID": {
			webhookSent: []string{"1"},
			msgID:       "",
		},
		"message sent through the webhook": {
			webhookSent:        []string{"1"},
			msgID:              "1",
			expectedWebhookIDs: []string{"1"},
		},
		"message sent by the bot user (e.g. a reply with webhooks enabled)": {
			webhookSent:    []string{"1"},
			msgID:          "2",
			expectedBotIDs: []string{"2"},
		},
		"split message sent through the webhook": {
			webhookSent:        []string{"1", "2", "3"},
			msgID:              "1;2;3",
			expectedWebhookIDs: []string{"1", "2", "3"},
		},
		"split message sent by the bot user": {
			msgID:          "4;5",
			expectedBotIDs: []string{"4", "5"},
		},
		"each part is routed on its own": {
			webhookSent:        []string{"1", "3"},
			msgID:              "1;2;3",
			expectedWebhookIDs: []string{"1", "3"},
			expectedBotIDs:     []string{"2"},
		},
	}

	for testname, testcase := range testcases {
		webhookIDs, botIDs := partitionDeleteIDs(testcase.msgID, newWebhookMessages(t, testcase.webhookSent...))
		assert.Equalf(t, testcase.expectedWebhookIDs, webhookIDs, "Should have routed the expected IDs through the webhook for testcase %s", testname)
		assert.Equalf(t, testcase.expectedBotIDs, botIDs, "Should have routed the expected IDs through the bot user for testcase %s", testname)
	}
}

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

// webhookRecorder answers every Discord REST request with a sent message and
// records the content of each webhook execution.
type webhookRecorder struct {
	contents []string
}

func (r *webhookRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var params discordgo.WebhookParams

	mediaType, mediaParams, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}

	if mediaType == "multipart/form-data" {
		var form *multipart.Form

		form, err = multipart.NewReader(req.Body, mediaParams["boundary"]).ReadForm(1 << 20)
		if err != nil {
			return nil, err
		}

		err = json.Unmarshal([]byte(form.Value["payload_json"][0]), &params)
		if err != nil {
			return nil, err
		}
	} else {
		err = json.NewDecoder(req.Body).Decode(&params)
		if err != nil {
			return nil, err
		}
	}

	r.contents = append(r.contents, params.Content)

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"` + strconv.Itoa(len(r.contents)) + `"}`)),
		Request:    req,
	}, nil
}

func newWebhookSendTestBridge(t *testing.T) (*Bdiscord, *webhookRecorder) {
	t.Helper()

	session, err := discordgo.New("Bot token")
	require.NoError(t, err)

	recorder := &webhookRecorder{}
	session.Client = &http.Client{Transport: recorder}

	b, _ := newReactionTestBridge()
	b.Bridge.Config = config.NewConfigFromString(b.Log.Logger, []byte("[discord.test]\n"))
	b.nickMemberMap = map[string]*discordgo.Member{"alice": {User: &discordgo.User{ID: "7"}}}
	b.transmitter = transmitter.New(session, testGuild, "matterbridge", false)
	b.transmitter.Log = b.Log
	b.webhookMessages = newWebhookMessages(t)

	require.False(t, b.transmitter.AddWebhook(testChannel, &discordgo.Webhook{ID: "1", Token: "secret"}))

	return b, recorder
}

func TestHandleEventWebhookFileCommentWithMention(t *testing.T) {
	data := []byte("image")

	cases := map[string]struct {
		text, comment string
		contents      []string
	}{
		"caption repeating the text is not posted twice": {
			text: "look @alice", comment: "look @alice",
			contents: []string{"look <@7>", ""},
		},
		"caption differing from the text keeps its mention": {
			text: "hi @alice", comment: "for @alice",
			contents: []string{"hi <@7>", "for <@7>"},
		},
		"caption without text keeps its mention": {
			comment:  "for @alice",
			contents: []string{"for <@7>"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b, recorder := newWebhookSendTestBridge(t)

			msg := config.Message{
				Text: tc.text, Channel: "ID:" + testChannel, Username: "bob",
				Extra: map[string][]any{"file": {config.FileInfo{Name: "a.png", Data: &data, Comment: tc.comment}}},
			}

			_, err := b.handleEventWebhook(&msg, testChannel)
			require.NoError(t, err)
			assert.Equal(t, tc.contents, recorder.contents)
		})
	}
}

func TestRecordWebhookIDs(t *testing.T) {
	webhookMessages := newWebhookMessages(t)

	b := new(Bdiscord)
	b.webhookMessages = webhookMessages

	assert.Equal(t, "1;2", b.recordWebhookIDs("1", "", "2"))
	assert.True(t, webhookMessages.Contains("1"))
	assert.True(t, webhookMessages.Contains("2"))
	assert.False(t, webhookMessages.Contains(""))

	webhookIDs, botIDs := partitionDeleteIDs("1;2", webhookMessages)
	assert.Equal(t, []string{"1", "2"}, webhookIDs)
	assert.Empty(t, botIDs)
}
