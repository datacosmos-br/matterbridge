package bzulip

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	gzb "github.com/matterbridge/gozulipbot"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestSendFileWithoutURLEmitsTextOnce(t *testing.T) {
	var contents []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contents = append(contents, r.FormValue("content"))
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	t.Cleanup(server.Close)

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	bot := gzb.Bot{APIURL: server.URL + "/api/v1/"}
	b := &Bzulip{
		bot: bot.Init(),
		Config: &bridge.Config{Bridge: &bridge.Bridge{
			Log:     logrus.NewEntry(logger),
			General: &config.Protocol{},
		}},
	}

	_, err := b.Send(config.Message{
		Username: "alice: ",
		Text:     "hello",
		Channel:  "general/topic:chat",
		Extra: map[string][]any{
			"file": {config.FileInfo{Name: "a.png", Comment: "hello"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"alice: hello"}, contents)
}
