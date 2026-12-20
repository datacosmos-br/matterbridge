package bmsteams

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
	msgraph "github.com/yaegashi/msgraph.go/beta"
)

func TestSendFiles(t *testing.T) {
	var (
		requests []string
		postBody []byte
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/teams/team1/channels/chan1/filesFolder":
			_, _ = io.WriteString(w, `{"id":"folder1","parentReference":{"driveId":"drive1"}}`)
		case r.Method == http.MethodPut && r.URL.Path == "/drives/drive1/items/folder1:/note.txt:/content":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/drives/drive1/items/folder1:/note.txt:":
			_, _ = io.WriteString(w, `{"id":"item1","name":"note.txt","eTag":"\"{11111111-2222-3333-4444-555555555555},1\"","webDavUrl":"https://sharepoint/note.txt"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/teams/team1/channels/chan1/messages":
			postBody, _ = io.ReadAll(r.Body)

			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"m1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	b := newTestBridge()
	b.gc = msgraph.NewClient(srv.Client())
	b.gc.SetURL(srv.URL)
	b.ctx = context.Background()

	data := []byte("hello file")
	id, err := b.Send(config.Message{ //nolint:exhaustruct_v5
		Channel:  "chan1",
		Username: "alice",
		Text:     " see file",
		Extra:    map[string][]any{"file": {config.FileInfo{Name: "note.txt", Data: &data}}},
	})
	require.NoError(t, err)
	require.Equal(t, "m1", id)

	require.Equal(t, []string{
		"GET /teams/team1/channels/chan1/filesFolder",
		"PUT /drives/drive1/items/folder1:/note.txt:/content",
		"GET /drives/drive1/items/folder1:/note.txt:",
		"POST /teams/team1/channels/chan1/messages",
	}, requests)

	var sent msgraph.ChatMessage

	require.NoError(t, json.Unmarshal(postBody, &sent))
	require.NotNil(t, sent.Body)
	require.Equal(t, `alice see file<attachment id="11111111-2222-3333-4444-555555555555"></attachment>`, *sent.Body.Content)
	require.Len(t, sent.Attachments, 1)
	require.Equal(t, "11111111-2222-3333-4444-555555555555", *sent.Attachments[0].ID)
	require.Equal(t, "reference", *sent.Attachments[0].ContentType)
	require.Equal(t, "https://sharepoint/note.txt", *sent.Attachments[0].ContentURL)
	require.Equal(t, "note.txt", *sent.Attachments[0].Name)
}
