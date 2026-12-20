package bsshchat

import (
	"bytes"
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func TestSendFileWithoutURLEmitsTextOnce(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var out bytes.Buffer

	b := &Bsshchat{
		w: nopCloser{&out},
		Config: &bridge.Config{Bridge: &bridge.Bridge{
			Log:     logrus.NewEntry(logger),
			General: &config.Protocol{},
		}},
	}

	_, err := b.Send(config.Message{
		Username: "alice: ",
		Text:     "hello",
		Extra: map[string][]any{
			"file": {config.FileInfo{Name: "a.png", Comment: "hello"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "alice: hello\r\n", out.String())
}
