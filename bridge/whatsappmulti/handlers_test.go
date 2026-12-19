package bwhatsapp

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestRelayStickerSendsWebpAttachment(t *testing.T) {
	sender := types.NewJID("48111222333", types.DefaultUserServer)
	chat := types.NewJID("123456789", types.GroupServer)
	remote := make(chan config.Message, 1)

	b := &Bwhatsapp{
		Config: &bridge.Config{
			Bridge: &bridge.Bridge{
				Account:  "whatsapp.test",
				Protocol: "whatsapp",
				Log:      logrus.NewEntry(logrus.New()),
				General:  &config.Protocol{},
			},
			Remote: remote,
		},
		contacts:    map[types.JID]types.ContactInfo{sender: {FullName: "Alice"}},
		userAvatars: map[string]string{},
	}

	msg := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender},
			ID:            "STICKER1",
		},
		Message: &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}},
	}
	data := []byte("RIFF....WEBP")

	b.relaySticker(msg, data)

	rmsg := <-remote
	require.Equal(t, "Alice", rmsg.Username)
	require.Equal(t, chat.String(), rmsg.Channel)
	require.Equal(t, "whatsapp.test", rmsg.Account)
	require.Empty(t, rmsg.Text)

	files := rmsg.Extra["file"]
	require.Len(t, files, 1)

	file, ok := files[0].(config.FileInfo)
	require.True(t, ok)
	require.Equal(t, "STICKER1.webp", file.Name)
	require.Empty(t, file.Comment)
	require.Equal(t, data, *file.Data)
}
