package bmumble

import (
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestSendDropsDelete(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	b := &Bmumble{
		Config: &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logger)}},
		local:  make(chan config.Message, 1),
	}

	id, err := b.Send(config.Message{Event: config.EventMsgDelete, ID: "1"})
	require.NoError(t, err)
	require.Empty(t, id)
	require.Empty(t, b.local)
}
