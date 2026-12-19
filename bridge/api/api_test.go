package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/olahol/melody"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func newTestAPI(remote chan config.Message) *API {
	logger := logrus.New()
	br := &bridge.Bridge{}
	br.Account = "api.test"
	br.Log = logger.WithField("prefix", "api")

	api := &API{}
	api.Config = &bridge.Config{
		Bridge: br,
		Remote: remote,
	}
	api.mrouter = melody.New()

	return api
}

// TestStreamBroadcastsToEveryClient checks that each /api/stream client gets
// every message, instead of the clients taking turns on one shared buffer.
func TestStreamBroadcastsToEveryClient(t *testing.T) {
	api := newTestAPI(make(chan config.Message))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := echo.New().NewContext(r, echo.NewResponse(w, echo.New()))
		_ = api.handleStream(ctx)
	}))
	t.Cleanup(server.Close)

	const clients = 2

	decoders := make([]*json.Decoder, clients)

	for i := range decoders {
		client := &http.Client{Timeout: 2 * time.Second}

		resp, err := client.Get(server.URL) //nolint:noctx
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })

		decoders[i] = json.NewDecoder(resp.Body)

		var greet map[string]any
		require.NoError(t, decoders[i].Decode(&greet))
		require.Equal(t, config.EventAPIConnected, greet["event"])
	}

	// Both handlers are past their greeting; give them time to start waiting.
	time.Sleep(200 * time.Millisecond)

	texts := []string{"first", "second", "third"}
	for _, text := range texts {
		_, err := api.Send(config.Message{Text: text, Username: "user"})
		require.NoError(t, err)
	}

	for _, dec := range decoders {
		for _, text := range texts {
			var msg map[string]any
			require.NoError(t, dec.Decode(&msg))
			require.Equal(t, text, msg["text"])
		}
	}
}
