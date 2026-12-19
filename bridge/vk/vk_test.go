package bvk

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SevereCloud/vksdk/v2/api"
	"github.com/SevereCloud/vksdk/v2/object"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestReplyParentID(t *testing.T) {
	require.Empty(t, replyParentID(object.MessagesMessage{}))

	msg := object.MessagesMessage{ReplyMessage: &object.MessagesMessage{ConversationMessageID: 7}}
	require.Equal(t, "7", replyParentID(msg))
}

func TestSendDelete(t *testing.T) {
	var (
		method string
		params api.Params
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.URL.Path

		require.NoError(t, r.ParseForm())

		params = api.Params{}

		for k, v := range r.Form {
			if len(v) > 0 {
				params[k] = v[0]
			}
		}

		w.Header().Set("Content-Type", "application/json")

		_, _ = io.WriteString(w, `{"response":{}}`)
	}))
	t.Cleanup(srv.Close)

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	b := &Bvk{Config: &bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logger)}}}
	b.c = api.NewVK("token")
	b.c.MethodURL = srv.URL + "/"
	b.c.Client = srv.Client()

	id, err := b.Send(config.Message{Event: config.EventMsgDelete, ID: "42", Channel: "123"})
	require.NoError(t, err)
	require.Empty(t, id)
	require.Equal(t, "/messages.delete", method)
	require.Equal(t, "42", params["cmids"])
	require.Equal(t, "123", params["peer_id"])
	require.Equal(t, "1", fmt.Sprint(params["delete_for_everyone"]))
}
