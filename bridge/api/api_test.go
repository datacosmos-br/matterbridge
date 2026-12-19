package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// postMessage posts body to /api/message and returns the response status and
// the message the handler sent to the gateway (zero when none was sent).
func postMessage(t *testing.T, api *API, remote chan config.Message, body string) (int, config.Message) {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/message", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	e := echo.New()
	e.HTTPErrorHandler(api.handlePostMessage(e.NewContext(req, rec)), e.NewContext(req, rec))

	select {
	case message := <-remote:
		return rec.Code, message
	default:
		return rec.Code, config.Message{}
	}
}

// TestPostMessageEditAndDelete checks that a posted message gets an ID that a
// later post can edit or delete, which the gateway resolves to the relayed
// copies of the message.
func TestPostMessageEditAndDelete(t *testing.T) {
	remote := make(chan config.Message, 1)
	api := newTestAPI(remote)

	code, created := postMessage(t, api, remote, `{"text":"hello","username":"user","gateway":"gw"}`)
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, created.ID)

	code, other := postMessage(t, api, remote, `{"text":"hello","username":"user","gateway":"gw"}`)
	require.Equal(t, http.StatusOK, code)
	require.NotEqual(t, created.ID, other.ID)

	code, edited := postMessage(t, api, remote, `{"id":"`+created.ID+`","text":"edited","username":"user","gateway":"gw"}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, created.ID, edited.ID)
	require.Equal(t, "edited", edited.Text)

	code, deleted := postMessage(t, api, remote, `{"id":"`+created.ID+`","event":"msg_delete","username":"user","gateway":"gw"}`)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, created.ID, deleted.ID)
	require.Equal(t, config.EventMsgDelete, deleted.Event)

	code, sent := postMessage(t, api, remote, `{"event":"msg_delete","username":"user","gateway":"gw"}`)
	require.Equal(t, http.StatusBadRequest, code)
	require.Empty(t, sent.Username, "a delete without id must not reach the gateway")
}
