package btelegram

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	tgbotapi "github.com/matterbridge/telegram-bot-api/v6"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCaptionFits(t *testing.T) {
	// An emoji outside the Basic Multilingual Plane takes two UTF-16 code units.
	const emoji = "\U0001F600"

	tests := map[string]struct {
		caption string
		fits    bool
	}{
		"empty":                   {caption: "", fits: true},
		"at the limit":            {caption: strings.Repeat("a", captionLimit), fits: true},
		"over the limit":          {caption: strings.Repeat("a", captionLimit+1), fits: false},
		"emoji at the limit":      {caption: strings.Repeat(emoji, captionLimit/2), fits: true},
		"emoji counted as two":    {caption: strings.Repeat(emoji, captionLimit/2+1), fits: false},
		"multi-byte runes as one": {caption: strings.Repeat("é", captionLimit), fits: true},
	}

	for name, tc := range tests {
		assert.Equalf(t, tc.fits, captionFits(tc.caption), "case '%s' failed", name)
	}
}

func TestHandleUploadFileFailsWhenCommentIsNotSent(t *testing.T) {
	var mediaSent atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"bot"}}`)
		case "sendMessage":
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message is too long"}`)
		default:
			mediaSent.Store(true)

			_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
		}
	}))
	defer srv.Close()

	b := newTestBridge(t, srv)

	data := []byte("file")
	msg := config.Message{Extra: map[string][]any{"file": {config.FileInfo{
		Name:    "a.jpg",
		Data:    &data,
		Comment: strings.Repeat("a", captionLimit+1),
	}}}}

	_, err := b.handleUploadFile(&msg, 1, 0, 0)
	require.Error(t, err)
	assert.False(t, mediaSent.Load(), "the file was sent without its comment")
}

func TestDeleteRemovesTheCommentSentWithTheFiles(t *testing.T) {
	var (
		mu      sync.Mutex
		deleted []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"bot"}}`)
		case "sendMessage":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":5,"date":0,"chat":{"id":1}}}`)
		case "sendMediaGroup":
			_, _ = io.WriteString(w, `{"ok":true,"result":[`+
				`{"message_id":7,"date":0,"chat":{"id":1}},{"message_id":8,"date":0,"chat":{"id":1}}]}`)
		case "deleteMessage":
			mu.Lock()
			defer mu.Unlock()

			deleted = append(deleted, r.FormValue("message_id"))

			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	b := newTestBridge(t, srv)

	data := []byte("file")
	msg := config.Message{Extra: map[string][]any{"file": {
		config.FileInfo{Name: "a.jpg", Data: &data, Comment: strings.Repeat("a", captionLimit+1)},
		config.FileInfo{Name: "b.jpg", Data: &data},
	}}}

	id, err := b.handleUploadFile(&msg, 1, 0, 0)
	require.NoError(t, err)

	_, err = b.handleDelete(&config.Message{ID: id}, 1)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"5", "7", "8"}, deleted, "the bridged messages were not all deleted")
}

// newTestBridge returns a bridge whose Telegram API is served by srv.
func newTestBridge(t *testing.T, srv *httptest.Server) *Btelegram {
	t.Helper()

	api, err := tgbotapi.NewBotAPIWithAPIEndpoint("token", srv.URL+"/bot%s/%s")
	require.NoError(t, err)

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	br := bridge.New(&config.Bridge{Account: "telegram.test"})
	br.Config = config.NewConfigFromString(logger, []byte("[telegram.test]\n"))
	br.Log = logger.WithField("prefix", "telegram")

	return &Btelegram{c: api, Config: &bridge.Config{Bridge: br}, avatarMap: map[string]string{}}
}

func TestHandleUploadFileSendsASharedCommentOnce(t *testing.T) {
	var comments atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"bot"}}`)
		case "sendMessage":
			comments.Add(1)

			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":5,"date":0,"chat":{"id":1}}}`)
		default:
			_, _ = io.WriteString(w, `{"ok":true,"result":[`+
				`{"message_id":7,"date":0,"chat":{"id":1}},{"message_id":8,"date":0,"chat":{"id":1}}]}`)
		}
	}))
	defer srv.Close()

	b := newTestBridge(t, srv)

	data := []byte("file")
	long := strings.Repeat("a", captionLimit+1)
	msg := config.Message{Extra: map[string][]any{"file": {
		config.FileInfo{Name: "a.jpg", Data: &data, Comment: long},
		config.FileInfo{Name: "b.jpg", Data: &data, Comment: long},
	}}}

	id, err := b.handleUploadFile(&msg, 1, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(1), comments.Load(), "the shared comment was sent more than once")
	assert.Equal(t, "7;8;5", id, "the comment is bridged once")
}

func TestHandleEditUsesTheFirstOfSeveralIDs(t *testing.T) {
	var edited atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "getMe":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"bot"}}`)
		case "editMessageText":
			edited.Store(r.FormValue("message_id"))

			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7,"date":0,"chat":{"id":1}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	b := newTestBridge(t, srv)

	_, err := b.handleEdit(&config.Message{ID: "7;8", Text: "new"}, 1)
	require.NoError(t, err)
	assert.Equal(t, "7", edited.Load())
}
