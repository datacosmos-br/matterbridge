package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/olahol/melody"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

const (
	channel2       = "channel2"
	channelOmitted = ""
)

func TestHandlePostMessageChannel(t *testing.T) {
	tests := []struct {
		channelJSON string
		text        string
		wantChannel string
	}{
		{channelJSON: channelOmitted, text: "http-channel omitted", wantChannel: apiChannel},
		{channelJSON: `,"channel":"` + channel2 + `"`, text: "http-channel2", wantChannel: channel2},
		{channelJSON: `,"channel":"` + apiChannel + `"`, text: "http-api", wantChannel: apiChannel},
	}

	remote := make(chan config.Message, len(tests))
	api := newTestAPI(remote)

	for _, tt := range tests {
		body := `{"text":"` + tt.text + `","username":"user","gateway":"gateway1"` + tt.channelJSON + `}`
		req := httptest.NewRequest(http.MethodPost, "/api/message", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		rec := httptest.NewRecorder()
		ctx := echo.New().NewContext(req, rec)

		require.NoError(t, api.handlePostMessage(ctx))
	}

	received := make(map[string]config.Message, len(tests))

	for range tests {
		message := <-remote
		received[message.Text] = message
	}

	require.Len(t, received, len(tests))

	for _, tt := range tests {
		message, ok := received[tt.text]
		require.True(t, ok, "missing message %q", tt.text)
		require.Equal(t, tt.wantChannel, message.Channel)
	}
}

func TestHandleWebsocketChannel(t *testing.T) {
	tests := []struct {
		channelJSON string
		text        string
		wantChannel string
	}{
		{channelJSON: channelOmitted, text: "ws-channel omitted", wantChannel: apiChannel},
		{channelJSON: `,"channel":"` + channel2 + `"`, text: "ws-channel2", wantChannel: channel2},
		{channelJSON: `,"channel":"` + apiChannel + `"`, text: "ws-api", wantChannel: apiChannel},
	}

	remote := make(chan config.Message, len(tests))
	api := newTestAPI(remote)
	e := echo.New()
	e.GET("/", api.handleWebsocket)

	server := httptest.NewServer(e)
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	conn, response, err := websocket.DefaultDialer.Dial(url, nil)

	if response != nil {
		defer func() { _ = response.Body.Close() }()
	}

	require.NoError(t, err)

	for _, tt := range tests {
		body := `{"text":"` + tt.text + `","username":"user","gateway":"gateway1"` + tt.channelJSON + `}`
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(body)))
	}

	require.NoError(t, conn.Close())

	received := make(map[string]config.Message, len(tests))

	for range tests {
		select {
		case message := <-remote:
			received[message.Text] = message
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for WebSocket messages")
		}
	}

	require.Len(t, received, len(tests))

	for _, tt := range tests {
		message, ok := received[tt.text]
		require.True(t, ok, "missing message %q", tt.text)
		require.Equal(t, tt.wantChannel, message.Channel)
	}
}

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

	api.mrouter.HandleMessage(func(_ *melody.Session, msg []byte) {
		var message config.Message

		message.Channel = apiChannel

		err := json.Unmarshal(msg, &message) //nolint:musttag
		if err != nil {
			return
		}

		api.handleWebsocketMessage(message)
	})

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

// flushSendWriter is a ResponseWriter that runs onFirstFlush on its first
// Flush, the moment a stream client has just received its greeting, and
// reports every Write on writes.
type flushSendWriter struct {
	*httptest.ResponseRecorder

	writes       chan []byte
	onFirstFlush func()
}

func (w *flushSendWriter) Write(p []byte) (int, error) {
	w.writes <- append([]byte(nil), p...)

	return w.ResponseRecorder.Write(p)
}

func (w *flushSendWriter) Flush() {
	if f := w.onFirstFlush; f != nil {
		w.onFirstFlush = nil

		f()
	}

	w.ResponseRecorder.Flush()
}

// nextWrite returns the next chunk the stream handler wrote.
func nextWrite(t *testing.T, writes chan []byte) []byte {
	t.Helper()

	select {
	case data := <-writes:
		return data
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the stream to write")

		return nil
	}
}

// TestStreamDeliversMessageSentRightAfterGreeting checks that a message sent
// as soon as the greeting is flushed reaches the stream client.
func TestStreamDeliversMessageSentRightAfterGreeting(t *testing.T) {
	api := newTestAPI(make(chan config.Message))

	const text = "right after greeting"

	var sendErr error

	w := &flushSendWriter{
		ResponseRecorder: httptest.NewRecorder(),
		writes:           make(chan []byte, 8),
	}
	w.onFirstFlush = func() {
		_, sendErr = api.Send(config.Message{Text: text, Username: "user"})
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/stream", nil)
	e := echo.New()
	done := make(chan error, 1)

	go func() { done <- api.handleStream(e.NewContext(req, w)) }()

	var greet struct {
		Event string `json:"event"`
	}

	require.NoError(t, json.Unmarshal(nextWrite(t, w.writes), &greet))
	require.Equal(t, config.EventAPIConnected, greet.Event)

	var msg struct {
		Text string `json:"text"`
	}

	require.NoError(t, json.Unmarshal(nextWrite(t, w.writes), &msg))
	require.Equal(t, text, msg.Text)

	cancel()
	require.NoError(t, <-done)
	require.NoError(t, sendErr)
}

// TestStreamQueueDropsOldest checks that a full stream queue loses its oldest
// message, not the newest one.
func TestStreamQueueDropsOldest(t *testing.T) {
	api := newTestAPI(make(chan config.Message))

	queue := api.subscribe()

	t.Cleanup(func() { api.unsubscribe(queue) })

	for i := 1; i <= streamQueueSize+1; i++ {
		_, err := api.Send(config.Message{Text: "msg-" + strconv.Itoa(i), Username: "user"})
		require.NoError(t, err)
	}

	texts := make([]string, 0, streamQueueSize)

	for len(queue) > 0 {
		var msg struct {
			Text string `json:"text"`
		}

		require.NoError(t, json.Unmarshal(<-queue, &msg))

		texts = append(texts, msg.Text)
	}

	require.Len(t, texts, streamQueueSize)
	require.Equal(t, "msg-2", texts[0])
	require.Equal(t, "msg-"+strconv.Itoa(streamQueueSize+1), texts[len(texts)-1])
}

// TestWebsocketEchoesMessageWithID checks that a WebSocket client gets its
// own message back with the ID assigned to it.
func TestWebsocketEchoesMessageWithID(t *testing.T) {
	api := newTestAPI(make(chan config.Message, 1))
	e := echo.New()
	e.GET("/", api.handleWebsocket)

	server := httptest.NewServer(e)
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	conn, response, err := websocket.DefaultDialer.Dial(url, nil)

	if response != nil {
		defer func() { _ = response.Body.Close() }()
	}

	require.NoError(t, err)

	defer func() { _ = conn.Close() }()

	const text = "echo me"

	body := `{"text":"` + text + `","username":"user","gateway":"gw"}`
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(body)))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))

	_, data, err := conn.ReadMessage()
	require.NoError(t, err)

	var echoed struct {
		Text string `json:"text"`
		ID   string `json:"id"`
	}

	require.NoError(t, json.Unmarshal(data, &echoed))
	require.Equal(t, text, echoed.Text)
	require.NotEmpty(t, echoed.ID)
}
