package bmsteams

import (
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

func newTestBridge() *Bmsteams {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	return &Bmsteams{Config: &bridge.Config{Bridge: &bridge.Bridge{
		Account: "msteams.corp",
		Log:     logrus.NewEntry(logger),
		Config:  config.NewConfigFromString(logger, []byte("[msteams.corp]\nTeamID=\"team1\"\n")),
	}}}
}

func TestConvertToMD(t *testing.T) {
	b := newTestBridge()

	// Text without an HTML div is relayed unchanged.
	assert.Equal(t, "plain text", b.convertToMD("plain text"))
	assert.Equal(t, "<p>no div</p>", b.convertToMD("<p>no div</p>"))

	// Teams sends HTML bodies wrapped in div: they are converted to markdown.
	md := b.convertToMD("<div>Hello <b>world</b></div>")
	assert.Contains(t, md, "Hello")
	assert.Contains(t, md, "**world**")
}
