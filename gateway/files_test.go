package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
)

// TestHandleFilesKeepsSanitizedAttachments checks that an attachment survives
// sanitation: a valid file stays on the message with its sanitized name and is
// placed on the media server, and only a malicious one is dropped.
func TestHandleFilesKeepsSanitizedAttachments(t *testing.T) {
	dir := t.TempDir()
	general := fmt.Sprintf("MediaDownloadPath=%q\nMediaServerDownload=\"https://media.test\"", dir)
	r, _ := newDeleteRouter(t, general)
	gw := r.Gateways["gw"]

	data := []byte("picture")
	tooLong := make([]byte, 300)

	for i := range tooLong {
		tooLong[i] = 'a'
	}

	msg := config.Message{Extra: map[string][]any{fileKey: {
		config.FileInfo{Name: "my photo!.png", Data: &data},
		config.FileInfo{Name: string(tooLong), Data: &data},
	}}}

	gw.handleFiles(&msg)

	require.Len(t, msg.Extra[fileKey], 1)

	fi, ok := msg.Extra[fileKey][0].(config.FileInfo)
	require.True(t, ok)
	require.Equal(t, "my_photo_.png", fi.Name)
	require.Equal(t, "https://media.test/"+fi.SHA+"/my_photo_.png", fi.URL)

	media, err := os.OpenRoot(dir)
	require.NoError(t, err)

	defer func() { require.NoError(t, media.Close()) }()

	stored, err := media.ReadFile(filepath.Join(fi.SHA, fi.Name))
	require.NoError(t, err)
	require.Equal(t, data, stored)
}

// fileKey is the Extra key holding a message's files.
const fileKey = "file"

const twoGatewaysConfig = `
[rec.a]
server=""
ReplaceMessages=[ ["^","[a] "] ]
[rec.b]
server=""
[rec.c]
server=""

[[gateway]]
    name = "gw1"
    enable = true

    [[gateway.inout]]
    account = "rec.a"
    channel = "a"

    [[gateway.inout]]
    account = "rec.b"
    channel = "b"

[[gateway]]
    name = "gw2"
    enable = true

    [[gateway.inout]]
    account = "rec.a"
    channel = "a"

    [[gateway.inout]]
    account = "rec.c"
    channel = "c"
`

// TestFilesCommentFollowsEachGatewayText checks that a message with a file and
// no comment reaches every gateway with the text once: the comment copied into
// the file is the text that gateway sends, even when ReplaceMessages changes
// the text again for each gateway.
func TestFilesCommentFollowsEachGatewayText(t *testing.T) {
	r, recs := newRecordingRouter(t, twoGatewaysConfig)

	msg := recMsg("rec.a", "a", "src-1", "", "hello")
	msg.Extra = map[string][]any{fileKey: {config.FileInfo{Name: "f.txt"}}}
	r.routeMessage(msg)

	for _, account := range []string{"rec.b", "rec.c"} {
		sent := recs[account].take()
		require.Len(t, sent, 1, account)
		require.Len(t, sent[0].Extra[fileKey], 1, account)

		fi, ok := sent[0].Extra[fileKey][0].(config.FileInfo)
		require.True(t, ok, account)
		require.Equal(t, sent[0].Text, fi.Comment, account)
		require.Empty(t, sent[0].FileComment(&fi), account)
	}
}
