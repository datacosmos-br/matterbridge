package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/olahol/melody"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// testUsername is the sender of the messages the tests send.
const testUsername = "user"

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
		_, err := api.Send(config.Message{Text: text, Username: testUsername})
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
		_, sendErr = api.Send(config.Message{Text: text, Username: testUsername})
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
		_, err := api.Send(config.Message{Text: "msg-" + strconv.Itoa(i), Username: testUsername})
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
