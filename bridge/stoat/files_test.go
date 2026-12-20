package stoat

import (
	"io"
	"strings"
	"testing"

	"codeberg.org/jersey/lightning/pkg/lightning"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

// messagePlugin keeps the messages it was asked to send.
type messagePlugin struct {
	lightning.Plugin

	sent []lightning.Message
}

func (p *messagePlugin) SendMessage(msg *lightning.Message, _ *lightning.MessageOptions) ([]string, error) {
	p.sent = append(p.sent, *msg)

	return []string{"id"}, nil
}

func TestSendAttachmentPrefersURLOverData(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "stoat.test", logrus.NewEntry(logger)

	var cfg bridge.Config

	cfg.Bridge = &br

	plugin := &messagePlugin{Plugin: nil, sent: nil}
	b := Bstoat{Config: &cfg, plugin: plugin}

	data := []byte("\x89PNG\r\n\x1a\nbytes")

	var msg config.Message

	msg.Channel = "channel"
	msg.Extra = map[string][]any{"file": {
		config.FileInfo{Name: "both.png", Data: &data, URL: "https://cdn.example/both.png", Size: 1},
		config.FileInfo{Name: "data.png", Data: &data, Size: 1},
	}}

	_, err := b.Send(msg)
	assert.NoError(t, err)

	if !assert.Len(t, plugin.sent, 1) || !assert.Len(t, plugin.sent[0].Attachments, 2) {
		return
	}

	attachments := plugin.sent[0].Attachments
	assert.Equal(t, "https://cdn.example/both.png", attachments[0].URL, "a hosted file is sent by URL")
	assert.True(t, strings.HasPrefix(attachments[1].URL, "data:"), "a file with only data is inlined")
}
